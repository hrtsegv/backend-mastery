---
title: "DNS"
description: How a name becomes an address — the resolution path, why every lookup is a round trip the net package does not cache, how Go chooses between its own resolver and the C library's, DNS as service discovery, and the failure modes that take down Kubernetes clusters.
---

# DNS

A service starts failing intermittently with `no such host` for a dependency whose address has not changed in a year. A latency investigation finds that 8% of a service's request time is DNS — the same three names resolved, over and over, because nothing cached them. A Kubernetes cluster grinds to a crawl and the culprit turns out to be DNS: every pod resolving every service name through a single overloaded resolver, each lookup trying five variations of the name because of a search-domain rule nobody understood.

DNS is the step in Chapter 1's request path that comes before any of the rest, and it is the one most often invisible until it fails. It is also a distributed, cached, eventually-consistent system in its own right — a preview of Module 12 hiding in plain sight in every request. This chapter is how a name becomes an address, what Go does when you dial one, and why DNS is a top-three cause of production incidents in containerized environments.

:::tip[Predict first]
A Go program calls `http.Get("https://api.example.com/")` ten times in a row. How many DNS lookups happen, and does the net package cache the result between them? Then: the same program in a Kubernetes pod resolves `payments` (a bare service name). How many actual DNS queries might that one name generate before it resolves, and why?
:::

## The resolution path

A name like `api.example.com` becomes an IP through a hierarchy of servers, walked by a **recursive resolver** (your ISP's, your cloud's, `8.8.8.8`, or in a container the one in `/etc/resolv.conf`):

```mermaid
sequenceDiagram
    participant A as app / stub resolver
    participant R as recursive resolver
    participant Root as root servers
    participant TLD as .com servers
    participant Auth as example.com auth servers
    A->>R: A? api.example.com
    R->>Root: A? api.example.com
    Root-->>R: ask .com servers (referral)
    R->>TLD: A? api.example.com
    TLD-->>R: ask example.com servers (referral)
    R->>Auth: A? api.example.com
    Auth-->>R: 93.184.216.34 (TTL 300)
    R-->>A: 93.184.216.34
```

Your application (via its **stub resolver** — the thin client in libc or in Go) asks a recursive resolver one question and gets one answer; the recursive resolver does the walk down the hierarchy, caching each step by its **TTL**. The walk is usually short because the resolver has the upper levels cached; the last hop (the authoritative server for the domain) is the one that changes. Each query is typically **UDP** (Chapter 5) — one small packet each way, with TCP fallback for large responses (many records, DNSSEC) — which is why DNS is the canonical single-packet request-response and why a lost query is simply retried after a timeout.

A name can have several record types: **A** (IPv4), **AAAA** (IPv6), **CNAME** (an alias to another name, resolved recursively), **SRV** (service records with host, port, priority, weight — used by some service-discovery systems), **TXT**, and others. A backend service dialing a name typically gets A and AAAA records and must be ready for both (Chapter 2's dual-stack point).

## Every lookup is a round trip — and Go does not cache

Here is the fact that surprises people, measured with `projects/labs/03-networking/dnslookup` resolving `example.com` ten times through Go's resolver:

```
lookup  1: 104.3ms  addrs=[104.20.23.154 172.66.147.243] err=<nil>
lookup  2:   6.4ms  addrs=[104.20.23.154 172.66.147.243] err=<nil>
lookup  3:   5.6ms  addrs=[104.20.23.154 172.66.147.243] err=<nil>
lookup 10:   2.8ms  addrs=[104.20.23.154 172.66.147.243] err=<nil>
10 lookups, mean 14.3ms — every one a network round trip
```

The first lookup was 104 ms (the full recursive walk, cold). The rest were single-digit milliseconds — but *not zero*, and not free: each is a real query to the recursive resolver, which had the answer cached and returned it fast. **Go's `net` package does not cache DNS results** (**[Implementation detail]**, and a deliberate design choice — the standard library leaves caching to the recursive resolver and the OS). It only merges lookups for the same name that run at the same moment into one. So a Go service that resolves the same name on every request makes a DNS query on every request; the recursive resolver's cache makes each cheap, but each is still a round trip to that resolver, and if the resolver is slow, overloaded, or far away, that cost is on every request — the 8% incident. This is different from a browser or many other runtimes, which keep an in-process cache, and it is the reason production Go services that call a small set of names often add a small caching layer (or rely on connection reuse, Chapter 11, so the name is resolved once per connection rather than once per request — the real mitigation).

The 104 ms first lookup versus 3 ms warm is the caching hierarchy working; the fact that even the warm ones are round trips is the thing to design around.

## How Go decides which resolver to use

Go has two resolvers, and which one runs affects behavior in ways that cause real incidents:

- **The pure-Go resolver** — Go's own DNS client, which reads `/etc/resolv.conf` and talks to the nameservers directly. It runs each lookup on a goroutine (no thread pinned), respects the `context` deadline, and does not depend on the C library.
- **The cgo resolver** — calls the C library's `getaddrinfo`, which respects the full system configuration (`/etc/nsswitch.conf`, NSS modules like `mdns`, `sssd`, LDAP), but blocks an OS thread per lookup (Module 02: `getaddrinfo` is a blocking syscall path) and does not honor Go context deadlines as cleanly.

Go chooses at runtime. On Linux it prefers its own resolver, and switches to cgo if `/etc/nsswitch.conf` or `/etc/resolv.conf` ask for something that it can't do (**[Implementation detail]**, Go 1.26). You can force the choice with `GODEBUG=netdns=go` or `netdns=cgo`. The lab's `dnslookup` with `GODEBUG=netdns=go+2` shows the decision:

```
go package net: confVal.netCgo = false  netGo = true
go package net: GODEBUG setting forcing use of the Go resolver
go package net: hostLookupOrder(example.com) = files,dns
```

`hostLookupOrder(example.com) = files,dns` means: check `/etc/hosts` first (`files`), then DNS. The order and the resolver choice come from the system configuration, and the surprises are: (a) on a musl-based image (Alpine) the behavior differs from glibc, a classic "works on my Ubuntu, breaks in the Alpine container" bug; (b) the cgo resolver blocks a thread per lookup, and Go allows at most 500 of them at once, so in a DNS outage the 501st lookup waits in a queue behind lookups that are all timing out; (c) the pure-Go resolver's handling of `/etc/resolv.conf` options (search domains, `ndots`) is what produces the Kubernetes storm below. The **[Common practice]** for Go services in containers is the pure-Go resolver (often the default in a `FROM scratch` or distroless image with no libc), which is why understanding its `resolv.conf` handling matters.

## DNS as service discovery

DNS is the oldest and simplest service-discovery mechanism (Chapter 13 covers the alternatives): a name maps to the current set of addresses for a service, and clients resolve the name to find the service. Kubernetes is built on this — every Service gets a DNS name (`payments.default.svc.cluster.local`) that resolves to the Service's virtual IP (or, for a headless Service, to the pod IPs directly). It is appealing because it needs no client library — everything can already resolve names — but it inherits DNS's properties, and those properties are a preview of the distributed-systems modules:

- **It is cached and eventually consistent.** A name's mapping is cached by TTL at every layer. When a service's addresses change (a pod dies, a new one starts), clients holding a cached answer keep using the old one until the TTL expires. A short TTL means fresher discovery and more query load; a long TTL means less load and staler answers — the exact consistency-vs-cost trade-off of Module 09's caching and Module 12's replication, playing out in DNS.
- **Go's non-caching helps and hurts.** Because Go re-resolves, it picks up changes quickly — but only *per new connection*, and a long-lived connection pool (Chapter 11) resolves the name once at dial time and then holds the connection to a specific IP for the connection's lifetime, so a pod that goes away is not noticed until the connection breaks. This is the "DNS changed but my client is still talking to the dead pod" problem, and it is why service meshes and gRPC's own resolver (Chapter 13) re-resolve and rebalance actively rather than relying on connection-level DNS.
- **A round-robin DNS answer is not load balancing.** Returning multiple A records and letting clients pick one spreads load only if clients pick uniformly and re-resolve often; with caching and connection reuse, one unlucky answer can pin a client to one backend for a long time. Real balancing needs more (Chapter 12).

## The Kubernetes DNS storm

Now the third incident, and the answer to the prediction's second half. A pod's `/etc/resolv.conf` in Kubernetes typically looks like:

```
search default.svc.cluster.local svc.cluster.local cluster.local
nameserver 10.96.0.10
options ndots:5
```

The `search` list and `ndots:5` are the trap. `ndots:5` means: if the name you are resolving has *fewer than 5 dots*, try it with each search domain appended *first*, and only try it as-is if all of those fail. The search ends at the first name that exists. So the cost depends on where the name lives (this pod is in the namespace `default`):

| Name | Tried | DNS queries (A and AAAA) |
|---|---|---|
| `payments`, same namespace | `payments.default.svc.cluster.local`: found | 2 |
| `payments.shop`, another namespace | `….default.svc.cluster.local`: no; `payments.shop.svc.cluster.local`: found | 4 |
| `api.stripe.com`, external | three search domains: no; then `api.stripe.com`: found | **8**, six of them for nothing |
| `payments`, but it doesn't exist (a typo, or deleted) | all four: no | 8 |

External names are the expensive ones, and they are often the ones that a service resolves most. Even `payments.default.svc.cluster.local` has only 4 dots, so without a final dot it goes through the search list as well. Multiply by every pod resolving every dependency on a short TTL through one CoreDNS deployment, and DNS becomes the cluster's bottleneck — the storm. The fixes are well known and instructive: use fully-qualified names with a trailing dot (`api.stripe.com.`: the dot says that the name is complete, so the search list is skipped), lower `ndots`, run a node-local DNS cache (NodeLocal DNSCache), and cache in the application. Knowing that `ndots:5` turns one name into many queries is one of the highest-value pieces of Kubernetes networking knowledge there is.

## Failure modes

DNS fails in ways that masquerade as other problems:

- **`no such host` (NXDOMAIN)** — some server said that the name does not exist. If it does exist, there are two usual explanations. One is **negative caching**: somebody asked before the record was created, and the "no" is cached for the negative TTL of the zone (from its SOA record), so it lives on for seconds to minutes. The other is several nameservers that don't know the same things, for example one inside the company network and one outside. An *overloaded* resolver gives other errors: `i/o timeout`, or `server misbehaving` (SERVFAIL). Go keeps the three apart, and so should your logs.
- **Slow resolution** — the resolver is overloaded or far; every request pays it (the 8% incident); the fix is caching and connection reuse.
- **Stale answers** — a cached mapping outlives a service's move; short TTLs and active re-resolution mitigate.
- **Resolver unavailable** — `/etc/resolv.conf` points at a dead nameserver, or CoreDNS is down; everything that resolves a name fails, which in a microservice cluster is everything. DNS is a single point of failure that is easy to forget is on the critical path of every request.
- **UDP truncation** — a response too large for one UDP packet is truncated and must retry over TCP; a resolver or firewall that blocks DNS-over-TCP then fails on large responses (many records, DNSSEC) while small ones work — the same small-works-large-fails signature as Chapter 2's MTU black hole, different layer.

## What breaks this design

DNS's own "what breaks this" is mostly the tension every cache has (Module 09) and every replicated, eventually-consistent system has ([Module 12](../12-replication-and-consistency/04-consistency-models.md)): TTL trades freshness against load; caching trades staleness against latency; and the whole thing is on the critical path of every request while being easy to treat as infrastructure that "just works". At scale the query volume is the pressure — a cluster's DNS load grows with pods × dependencies × request rate ÷ cache hit rate, and the `ndots` multiplier and Go's non-caching both push that number up. The design evolves toward node-local caches, application caches, and service-discovery systems (Chapter 13) that re-resolve actively and balance across the resolved set rather than pinning to one answer.

## Experiment

The claim under test: *every Go lookup is a round trip (no in-process cache); the resolver choice and search domains change behavior.*

```bash
# lab container
go run ./03-networking/dnslookup -host example.com -n 10           # warm vs cold, and no caching
GODEBUG=netdns=go+2 go run ./03-networking/dnslookup -host example.com -n 1 2>&1 | grep 'go package net'
dig example.com                                                    # the raw query and its TTL
dig +trace example.com | tail -20                                  # the recursive walk, hop by hop
cat /etc/resolv.conf                                               # search list, ndots, nameserver
```

Predict, then look:

1. The 10 warm lookups averaged 14 ms and none was 0 ms. If Go cached, what would lookups 2–10 cost? What does the non-zero cost tell you about where the caching actually is?
2. Run `dnslookup` with a name that does not exist (`-host nope.invalid`). Time the first and second failed lookups — is the *failure* faster the second time (negative caching)?
3. In a Kubernetes pod (if you have one), run `dig +search payments` and watch it try each search domain; count the queries with `dig +search +trace` or a `tcpdump -i any port 53`. Then `dig payments.default.svc.cluster.local.` (fully qualified, trailing dot) and count again.

## Exercises

1. **Debugging.** A Go service's p99 has a 100 ms component that appears only on cold connections and disappears under sustained load. Traces show the time is before the TCP connect. Name the cause, explain why load makes it disappear (connection reuse), and give two fixes.
2. **Debugging.** After migrating a service from an Ubuntu base image to Alpine, DNS resolution of an internal name starts failing in ways it never did. What changed (glibc vs. musl `getaddrinfo`, resolver selection), and how would you confirm it with `GODEBUG`?
3. **Estimation.** A cluster has 500 pods at 100 requests/s each. Every request calls 8 external APIs by name, with `ndots:5`, without connection reuse and without a cache in the application. Estimate the DNS query rate that hits CoreDNS. What remains of it with a trailing dot in every name? With connection reuse, if a connection lives for 5 minutes and each pod holds 10 per API? Which change would you make first?
4. **Design.** Your service calls three external APIs by name and its p99 shows DNS on the critical path. Design the caching: where (application, node-local, connection reuse), what TTL, and how you handle the API's addresses actually changing. What does each choice trade?

## Common misconceptions

- **"DNS is resolved once and cached by my program."** Go's `net` package does not cache; every lookup is a query. Caching is in the recursive resolver and (sometimes) the OS, not your process.
- **"A DNS lookup is instant."** It is a network round trip, single-digit milliseconds warm, 100+ ms cold; on every request if you resolve per request.
- **"DNS-based service discovery load-balances."** It spreads load only with uniform client selection and frequent re-resolution; caching and connection reuse pin clients to answers.
- **"`ndots` is an obscure setting."** In Kubernetes `ndots:5` makes every external lookup pay for three failed internal ones first — a top cause of cluster DNS overload.
- **"If the name exists, resolution succeeds."** If somebody asked before the name existed, negative caching repeats the "no" for the negative TTL.

## Interview perspective

DNS questions are usually incident-shaped: "requests are intermittently failing with no-such-host" (negative caching, resolver overload), "why is DNS 8% of our latency" (per-request lookups, no caching, fix with reuse/cache), "why did DNS take down the cluster" (`ndots`, one CoreDNS, no node-local cache). Strong answers know Go does not cache, know the `ndots` multiplier, and treat DNS as an eventually-consistent cached system on the critical path — a bridge to the distributed-systems modules.

## Solution to the prediction

Ten `http.Get` calls to the same name make **ten DNS lookups** — Go's `net` package does not cache between them (though the recursive resolver does, making 2–10 fast but not free). In practice a single `http.Client` reusing one pooled connection resolves once at dial time, so the *lookups* happen per new connection, not per request — which is the real mitigation. In a Kubernetes pod, resolving the bare name `payments` with `ndots:5` tries it against each `search` domain first — `payments.default.svc.cluster.local`, `payments.svc.cluster.local`, `payments.cluster.local`, then `payments` — and each attempt issues both an A and a AAAA query. It stops at the first hit: **two queries** if the service is in the same namespace, and **eight** in the worst case. External names are always that worst case.

## Summary

- A name resolves through a recursive resolver walking the root → TLD → authoritative hierarchy, cached at each level by TTL, over UDP with TCP fallback; A/AAAA/CNAME/SRV are the records a backend meets.
- Go's `net` package does not cache; every lookup is a round trip (measured: 104 ms cold, ~3–6 ms warm, never 0), so per-request resolution puts DNS on every request — mitigated by connection reuse and application caching.
- Go chooses the pure-Go resolver (context-aware, no thread pinned) or the cgo resolver (`getaddrinfo`, full NSS, blocks a thread); the choice (`GODEBUG=netdns`) causes glibc-vs-musl surprises, and a queue behind 500 blocked threads in an outage.
- DNS-based service discovery is cached and eventually consistent — a preview of Modules 09 and 12; connection pools pin to a resolved IP and miss changes until the connection breaks.
- `ndots:5` plus the Kubernetes search list turns every external name into eight queries, six of which fail; fully-qualified names, node-local DNS cache, and application caching are the fixes.

## Further reading

- *DNS and BIND*, 5th ed. — Liu & Albitz (book). The reference for how the hierarchy, caching, and record types actually work; dense but definitive.
- [Kubernetes DNS-Based Service Discovery](https://kubernetes.io/docs/concepts/services-networking/dns-pod-service/) and the `ndots` discussion in the Kubernetes docs and CoreDNS docs (docs). The `search`/`ndots` behavior and the NodeLocal DNSCache mitigation, from the source.
- [Go's `net` package resolver documentation and the `GODEBUG=netdns` settings](https://pkg.go.dev/net#hdr-Name_Resolution) (docs). Which resolver runs when, and how to force and observe the choice — required before debugging any Go DNS behavior.
