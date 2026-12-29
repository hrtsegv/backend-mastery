---
title: "Service discovery"
description: How a caller finds a callee — DNS, registries, and sidecars; client-side versus server-side balancing; and the consistency problem that makes every discovery system a distributed-systems problem in disguise.
---

# Service discovery

A deployment replaces every pod of a service. Callers keep sending requests to the old addresses for ninety seconds, because their DNS answers are cached and their connections are pinned. A new replica is added to absorb a traffic spike and receives nothing for ten minutes, because every existing client already has connections to the old replicas and no reason to re-resolve. A registry-based discovery system marks a healthy instance as dead during a brief network blip, all callers remove it simultaneously, the remaining instances absorb its traffic, and two of them fall over.

Chapter 12 assumed the load balancer already knew the backends. This chapter is how anything — a load balancer, a client library, a sidecar — learns *which addresses are currently serving a service*, and keeps that knowledge fresh as instances come and go. It is a short chapter with a long shadow: discovery is a **replicated, eventually-consistent view of a changing set**, which makes it the first genuinely distributed-systems problem in this module and a direct bridge to Module 11.

:::tip[Predict first]
A service scales from 3 to 6 replicas. Using DNS-based discovery with a 30-second TTL and clients that hold long-lived connection pools, how long until the new replicas receive a fair share of traffic — 30 seconds, a few minutes, or indefinitely? Then: name the one property that makes *every* discovery mechanism, no matter how it is implemented, unable to give callers a perfectly current view.
:::

## The three mechanisms

**DNS-based.** The service has a name; the name resolves to the current addresses. Kubernetes Services work this way (Chapter 6). It needs no client library — everything can already resolve names — which is its great strength and the source of its limits: DNS has no way to express health beyond "in the record or not", TTL governs freshness, and (Chapter 6) Go re-resolves per dial but a pooled connection is resolved once and then pinned.

**Registry-based.** Instances *register* themselves with a service registry (Consul, etcd, ZooKeeper, Eureka) and send **heartbeats**; the registry evicts instances whose heartbeats stop. Clients query or **watch** the registry for the current set. This adds real health information (a heartbeat is liveness evidence, not just a static record), push-based updates (a watch delivers changes in milliseconds rather than a TTL later), and metadata (version, zone, weight) — at the cost of running a consistent, highly-available registry, which is a consensus system (Module 13) and a new critical dependency.

**Sidecar / mesh.** A proxy runs beside each instance (Envoy in Istio/Linkerd); the mesh's control plane pushes the current endpoint set to every sidecar; the application connects to `localhost` and the sidecar routes. This moves discovery (and balancing, retries, mTLS, telemetry — Chapters 7, 12) out of every application and into one component, in any language, at the cost of an extra hop, a proxy per pod, and a control plane to operate.

The choice is the usual constraints question (Module 01): DNS when you have it and its freshness suffices; a registry when you need health, push updates, and metadata and can operate one; a mesh when you have many languages and want policy centralized, and can afford it.

## Client-side versus server-side balancing

Orthogonal to *how you learn the addresses* is *who picks one*:

- **Server-side**: the caller sends to one address (a load balancer, a virtual IP, a Kubernetes Service's cluster IP), and something in the path picks the backend (Chapter 12). Clients stay simple; the balancer is a hop and a shared fate.
- **Client-side**: the caller learns *all* the addresses and picks one itself, keeping connections to several. No extra hop, no shared-fate balancer, and (crucially for Chapter 9's gRPC problem) the caller can balance **per request or per stream** rather than per connection. The cost is a real client library in every language, and the caller must now handle health, retries, and rebalancing itself.

gRPC's standard answer is client-side: resolve the backend set, connect to all of them, `round_robin` across the connections. This is exactly the fix for the imbalance in Chapter 12, and it is why "gRPC load balancing" is usually a client-library topic rather than a network-appliance one.

## The consistency problem

Now the part that matters most, and the answer to the prediction's second half. Every discovery mechanism is a **cache of a changing set**, and no cache can be perfectly current. Between the moment an instance's true state changes and the moment a caller acts on that change, there is a window — and in that window callers are *wrong*:

- **Stale-positive**: a caller sends to an instance that is already gone → connection refused, reset, or timeout (Chapter 3's taxonomy). The dangerous variant is a *silent* one: the address is reassigned to a different, healthy process, and requests go somewhere unintended.
- **Stale-negative**: a caller does not yet know about a new instance → it receives no traffic (the second incident), so capacity added during a spike does not help until the window closes.

The window's size is the sum of propagation delays: for DNS, the record's TTL plus resolver caching plus (the big one) **how long the caller's existing connections live**, because a pooled connection to an old address survives re-resolution entirely. That is the answer to the prediction's first half: with long-lived pools, adding replicas may deliver *no* traffic to them **indefinitely** — not 30 seconds — because nothing forces existing clients to re-dial. This is why practical systems add: bounded connection lifetime (recycle connections every N minutes so re-resolution happens), active re-resolution (grpc-go's DNS resolver asks again when a connection breaks, at most every 30 s, but not on a timer: **[Implementation detail]**, grpc-go 1.84), or push-based updates (a registry watch or mesh control plane) that explicitly tell the client to rebalance.

The deeper point, which Module 11 will formalize: **you cannot distinguish "the instance is dead" from "I cannot reach the instance right now"** — the only tool is a timeout, and a timeout is a guess. That makes every discovery system a **failure detector** with a tuning knob between two bad outcomes:

- Detect too slowly → callers keep sending to dead instances (errors, latency).
- Detect too eagerly → healthy instances are evicted during a blip, their traffic lands on the survivors, and the survivors fall over — the third opening incident, and a small metastable failure (Module 01).

There is no setting that avoids both; there is only a choice about which error you prefer, informed by how costly each is. [Module 11](../11-distributed-foundations/07-failure-detection-and-membership.md) builds this properly (heartbeats, phi-accrual failure detection, the false-positive cost), and [Module 13](../13-consensus-and-coordination/07-consensus-in-production.md) shows what it takes to make the registry itself correct under partition. For now, the discipline is: **know your discovery window, and design callers to tolerate being wrong in both directions** — retry on connection failure to a stale address (with a budget, [Module 6](../06-go-production/10-client-resilience.md)), and do not assume a newly-added instance gets traffic without a mechanism that makes it happen.

## What breaks this design

- **Pinned connections defeat discovery** — new instances get nothing; bound connection lifetime or re-resolve actively.
- **TTL/heartbeat too long** — traffic to dead instances; too short — evictions during blips and load stampedes onto survivors.
- **The registry is a new critical dependency** — if it is down, can callers still use their last-known set? (They must: cache the last good answer and fail *open* on discovery, or a registry outage becomes a total outage.)
- **Discovery and health conflated** — removing an instance from discovery because a *dependency* is unhealthy removes all of them at once (Chapter 12's deep-health-check trap).
- **Balancing unit mismatch** — Chapter 12's gRPC problem: discovery delivered ten addresses, but connection-level balancing pinned everything to one.

## Experiment

Discovery needs a cluster to be interesting; the mechanisms in this chapter are best observed in the environment you actually run. In the lab container you can see the DNS half (Chapter 6's tools):

```bash
dig +short api.github.com                 # a name with multiple A records
dig api.github.com | grep -A2 'ANSWER SECTION'   # the TTL: your staleness window
go run ./03-networking/dnslookup -host api.github.com -n 5   # Go re-resolves every lookup
```

Predict, then reason:

1. Resolve a name with several A records twice. Does the order change (some resolvers rotate)? If a client always picks the first, what does that do to load distribution — and what does connection pooling do on top?
2. In a Kubernetes cluster (if you have one): `kubectl get endpointslices -l kubernetes.io/service-name=<svc>` shows the live set; scale the deployment and watch how fast it changes versus how fast an existing client's traffic actually shifts. The gap is the pinning effect.
3. Using Chapter 11's reuse-rate instrumentation: if a caller's connections live 90 seconds and a service's instances change every 5 minutes, what fraction of the time is the caller's view stale?

## Exercises

1. **Design.** Choose a discovery mechanism for (a) 8 internal Go services in one Kubernetes cluster, (b) 60 services in three languages across two clusters needing mTLS and per-request routing, (c) a client library shipped to third parties calling your public API. Justify each with the constraints, and name what each choice costs.
2. **Reasoning.** Explain, using the failure-detector framing, why lowering a heartbeat timeout from 30 s to 3 s makes some incidents better and others much worse. Construct the scenario where the 3 s setting causes an outage that the 30 s setting would not.
3. **Debugging.** After scaling a gRPC service from 3 to 9 replicas, the 6 new pods receive almost no traffic for an hour. Give the two mechanisms responsible (Chapters 9, 12, and this one), and the two fixes — one in the client's balancing, one in connection lifetime.
4. **Design.** Your discovery registry becomes unavailable. Describe what each caller should do, and why "fail closed" (refuse to route without a fresh answer) would turn a registry blip into a total outage. What must the client cache, and for how long?

## Common misconceptions

- **"Discovery gives clients the current set."** It gives a cached view with a propagation window; callers are wrong in both directions during it.
- **"A short TTL fixes staleness."** It shortens one component of the window and raises query load; the dominant component is usually connection lifetime, which TTL does not touch.
- **"DNS round-robin balances load."** Only with uniform client selection and frequent re-resolution; pooling and caching pin clients to answers (Chapter 6).
- **"If the instance is in the registry, it is healthy."** It last sent a heartbeat within the timeout. That is evidence, not proof — and the timeout is a guess (Module 11).
- **"The registry being down is an infrastructure problem, not mine."** If callers cannot route without it, it is your availability. Cache the last good set.

## Interview perspective

Discovery questions are usually about the *window*: "you scale up and the new instances get no traffic — why?" (connection pinning plus caching; the fixes), "how do you know an instance is dead?" (you cannot — a timeout is a guess; the eager/slow trade-off), "what happens when the registry is down?" (cache and fail open, or your registry's availability is your service's). Strong answers frame discovery as an eventually-consistent cache and a failure detector — exactly the framing Module 11 formalizes.

## Solution to the prediction

With DNS-based discovery, a 30-second TTL, and clients holding long-lived pools, the new replicas may receive a fair share **indefinitely** — not in 30 seconds. The TTL governs when a *new dial* would learn the new addresses, but existing pooled connections are already established to the old addresses and nothing forces them to re-dial; without bounded connection lifetime or active re-resolution, callers can keep using the old replicas for as long as their connections live. The property that prevents any mechanism from giving a perfectly current view: **you cannot distinguish a dead instance from an unreachable one** — detection relies on timeouts, which are guesses, so there is always a propagation window and always a choice between detecting too slowly (traffic to dead instances) and too eagerly (evicting healthy ones).

## Summary

- Three mechanisms: DNS (universal, TTL-bound, no health semantics), registry with heartbeats and watches (health and push updates, at the cost of a consensus system as a dependency), and sidecar/mesh (centralized policy, at the cost of a proxy per pod and a control plane).
- Orthogonally: server-side balancing (simple clients, an extra hop, shared fate) versus client-side (no hop, per-request balancing — the fix for gRPC's connection-level imbalance — at the cost of a library per language).
- Every mechanism is a cached view with a propagation window; callers are wrong in both directions during it, and the dominant term is usually **connection lifetime**, not TTL — new instances can get no traffic indefinitely without bounded lifetimes or active re-resolution.
- Discovery is a failure detector: detect slowly and send traffic to dead instances; detect eagerly and evict healthy ones during blips, stampeding load onto survivors. There is no setting that avoids both (Module 11).
- The registry is a critical dependency: cache the last good set and fail open, or its outage is your outage.

## Further reading

- [Kubernetes Services, Endpoints, and EndpointSlices](https://kubernetes.io/docs/concepts/services-networking/service/) (docs). How the live set is maintained and propagated, and why Endpoints changing is not the same as traffic shifting.
- [gRPC Load Balancing](https://grpc.io/blog/grpc-load-balancing/) — the gRPC design documentation (docs). The client-side resolver/balancer model, why it exists (Chapter 9's connection problem), and the trade-offs against proxy-based balancing.
- *SWIM: Scalable Weakly-consistent Infection-style Process Group Membership Protocol* — Das, Gupta, Motivala (paper, 2002). Membership and failure detection done properly; [Module 11](../11-distributed-foundations/07-failure-detection-and-membership.md) builds on it, and reading it now shows why the "is it dead?" question has no clean answer.
