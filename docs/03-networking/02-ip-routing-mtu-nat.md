---
title: "IP, routing, MTU, and NAT"
description: What the network layer actually promises (very little), how a packet is routed, why the MTU quietly determines your throughput and occasionally hangs a connection, and what NAT does to long-lived connections.
---

# IP, routing, MTU, and NAT

A service works perfectly until someone puts it behind a VPN, and then large responses hang — small ones are fine, large ones stall forever. A connection pool to a database is healthy until connections start dying after exactly five minutes of idle, on a network nobody changed. A packet capture on two machines that "can't talk" shows one side sending and the other receiving nothing. All three are the network layer — IP, the MTU, and NAT — doing exactly what they are specified to do, which is much less than most engineers assume.

TCP (Chapters 3–4) is built on IP, and IP's guarantees are the floor everything above stands on. This chapter is that floor: what IP promises, how a packet finds its way, why the maximum packet size is a number that silently governs throughput and occasionally breaks connections outright, and why the middleboxes between two services quietly rewrite and forget your connections.

:::tip[Predict first]
IP makes four promises about a packet you send. Write down what you think they are. Then: a server answers with 1 MB, with no application-level problem, but nothing of it arrives at the receiver. The connection neither errors nor completes. What single network-layer misconfiguration causes exactly this, and why does a 1 KB response over the same path work fine?
:::

## What IP promises

The Internet Protocol delivers a **packet** (a datagram) from a source IP address to a destination IP address, and that is nearly the whole specification. What it does *not* promise is the important part:

- **Not reliable.** A packet may be dropped — by a full queue in a router, a bit error, a congested link, a firewall. IP does not retransmit; it does not even tell you.
- **Not ordered.** Two packets to the same destination may take different routes and arrive in the opposite order.
- **Not unique.** A packet may be duplicated.
- **Not integrity-checked for its payload.** IPv4 has a header checksum (IPv6 drops even that); neither checksums the data. Corruption is caught, if at all, by higher layers.

So IP promises *best-effort, connectionless, unreliable* delivery of independent packets. Everything you rely on — that bytes arrive, in order, exactly once, uncorrupted — is built *on top* of this by TCP (or by QUIC, or by your application over UDP). This is the single most important fact about the network layer, and it is why [Module 11's](../11-distributed-foundations/01-partial-failure.md) "the network is not reliable" is not a warning but a specification: unreliability is what IP is *for*, because making the network layer dumb and pushing reliability to the endpoints is what let the Internet scale (the end-to-end argument, which Module 11 revisits).

A packet carries a source and destination address, a **TTL** (time-to-live: a hop counter, decremented by each router, that kills packets caught in a routing loop — and the mechanism `traceroute` abuses to map a path), a protocol number (6 = TCP, 17 = UDP), and the payload. IPv4 addresses are 32 bits and exhausted; IPv6 addresses are 128 bits and increasingly the default, and a backend service should assume it will be given both an A and a AAAA record (Chapter 6) and be able to dial either.

## Routing, briefly

A host sending a packet asks one question: is the destination on my local network (same subnet), or not? If local, it resolves the destination's link-layer (MAC) address with ARP (IPv4) or neighbor discovery (IPv6) and sends directly. If not, it sends to its **default gateway** — a router — which asks the same question and forwards toward the next hop, and so on. Each router has a forwarding table; the packet is relayed hop by hop, each hop an independent best-effort decision, until it reaches a router on the destination's network.

For a backend engineer the routing details matter rarely; three consequences matter often:

- **The path is not symmetric and not stable.** Packets from A to B and from B to A may take different routes, and the route can change mid-connection. This is why one-way latency is not always half the round trip, and why `traceroute` shows one direction only.
- **`localhost` is a route too.** In a container, `127.0.0.1` is the container's own loopback, not the host's (Module 02's network namespace); "connect to localhost" between two containers connects each to itself.
- **A blackhole is a routing decision.** A firewall or a route to nowhere silently discards packets; the sender sees no response and eventually times out. This module's `failures` experiment (Chapter 14) dialed `10.255.255.1` and watched five SYNs go out ~1 s apart with nothing back, for six seconds — that is IP's non-guarantee made visible.

## The MTU, and the hang it causes

Every link has a **maximum transmission unit** — the largest packet it will carry. Ethernet's is **1500 bytes** (**[Common practice]**; the standard, and what almost everything assumes). Loopback is huge (65536). Tunnels — VPN, WireGuard, IPsec, VXLAN, and the overlay networks under Kubernetes — wrap your packet in *their own* header, so the usable MTU inside the tunnel is smaller: 1400, 1380, 1420, depending on the encapsulation.

When a packet is larger than a link's MTU, one of two things happens:

1. **Fragmentation.** The router splits it into pieces that fit and the destination reassembles them. IPv4 routers could historically do this; it is slow, fragile (lose one fragment and the whole datagram is lost), and IPv6 forbids routers from doing it at all.
2. **"Too big" is signalled back.** With the **Don't Fragment** bit set (which TCP sets, to avoid fragmentation's fragility), a router that cannot forward the packet drops it and sends back an ICMP **"fragmentation needed"** message telling the sender the correct MTU. The sender lowers its packet size for that path. This is **Path MTU Discovery** (PMTUD), and it is how TCP finds the largest packet that fits end to end.

Now the opening hang. PMTUD depends entirely on that ICMP "too big" message getting back to the sender. A firewall configured to "drop all ICMP" — a depressingly common default, chosen by someone who thought ICMP was only `ping` and only a security risk — drops it. The sender never learns the path MTU. It keeps sending full-size packets; the router keeps dropping them silently; small packets (the handshake, a tiny response) fit and work, but the first *large* packet — a 1 MB response, which TCP sends as many full-1500-byte segments — vanishes, and the connection **hangs forever**: no error, no completion, because from TCP's point of view the segments were sent and simply never acknowledged, so it retransmits them (into the same black hole) until it gives up minutes later. This is the **PMTUD black hole**, and it is the answer to the prediction: small responses fit under even the reduced MTU and work; large ones exceed it and are silently dropped; and the tunnel or firewall that broke ICMP is usually the thing that was "just added". The fixes are to stop dropping ICMP, or to **clamp the MSS** — have the router rewrite TCP's advertised maximum segment size down to fit the tunnel (`iptables ... --clamp-mss-to-pmtu`), which is what well-configured VPNs and overlays do.

The MTU also governs *throughput*, quietly, even when nothing breaks. This module's `xfer` experiment (Chapter 4), run on loopback with the giant 65536 MTU versus a 1500-byte MTU, showed the difference the MTU makes to how the congestion window grows — a link that carries 1500-byte packets needs ~44× as many packets (and ACKs) as one carrying 65536-byte packets for the same bytes, and Chapter 4 shows how the packet count interacts with the congestion window to cap throughput. For now: **the MTU is a number that silently sits under all of your throughput, and a reduced MTU you did not know about is a common cause of "it's slower than it should be".** Inside a Kubernetes cluster, the pod-network MTU (often 1450 or lower after the overlay's encapsulation) is a real and frequently-missed number; `ip link show` reports it.

## NAT, and the connection that dies at five minutes

**Network Address Translation** lets many hosts behind one public IP share it: the NAT device (a home router, a cloud NAT gateway, a Kubernetes node doing SNAT for pod egress) rewrites the source address and port of outgoing packets to its own, remembers the mapping in a **translation table**, and rewrites the responses back. It is how IPv4 survived address exhaustion, and it is everywhere between your service and anything outside its immediate network.

NAT works by keeping per-connection state, and that state is the problem for backend services:

- **The mapping expires.** A NAT device holds each connection's entry for a timeout — often **as short as a few minutes for idle connections**, sometimes shorter for UDP. When a TCP connection sits idle past that timeout, the NAT *silently drops the mapping*. Neither endpoint is told. The connection is now half-dead: the next packet either side sends is translated by a NAT that no longer has the mapping and is dropped (or reset). This is the opening database incident — a pooled connection idle for exactly the NAT's timeout, then dead, on "a network nobody changed", because the NAT's default idle timeout is the thing nobody knew about. The fix is **TCP keep-alive** (Chapter 3): the client sends a tiny probe every N seconds, which keeps the NAT mapping fresh (and detects a dead peer). Go's dialer enables keep-alive with a 15-second interval by default (Module 02); a connection pool with keep-alive off and a cloud NAT in the path will lose idle connections on the NAT's schedule.
- **NAT changes the source port**, so the server sees the NAT's IP and port, not the client's. Any logic that keys on client IP (rate limiting, sticky routing, allow-lists) sees the NAT, and many clients collapse to one address — a NAT in front of a corporate network makes ten thousand users look like one IP, which a naive per-IP rate limiter ([Module 10](../10-scalability/09-rate-limiting-at-scale.md)) will throttle as a single abuser.
- **NAT limits connections.** The translation table has a finite size, and each connection needs a unique (external IP, external port) tuple per destination — the same ephemeral-port arithmetic as Module 02's `TIME_WAIT`, now applied to the *NAT's* port space, shared across everyone behind it. A cloud NAT gateway has a per-destination connection limit (tens of thousands), and a fleet that opens many connections to one external service can exhaust it — a real and confusing outage where connections fail with no error on either endpoint.

## What breaks this design

The network layer's failure modes, gathered, because they are the ones that hide from the application:

- **PMTUD black holes** — large transfers hang, small ones work; ICMP is being dropped or the MTU is wrong. Diagnose by sending progressively larger pings with DF set (`ping -M do -s <size>`) and watching where they stop.
- **NAT mapping expiry** — idle connections die after minutes with no error; fix with keep-alive shorter than the NAT timeout.
- **Asymmetric routing** — one direction works, the other silently fails, often a firewall that sees only half the connection and drops it as invalid.
- **Blackhole routes** — SYNs vanish, connect times out after the SYN-retry schedule.
- **IPv6 half-configured** — a AAAA record resolves, the client prefers IPv6, IPv6 routing is broken, and every request pays a connect timeout before falling back to IPv4 (Chapter 6's "happy eyeballs" mitigates this; a service that has it off pays the full timeout).

At 10× and 100× scale the NAT and MTU issues get *worse*, not better: more connections press harder on the NAT's port table, and the overlay MTU is a per-packet tax on all of the increased traffic. None of these are things TCP or your Go code can fix; they are the environment, and the skill is recognizing the *signature* — hang vs. reset vs. timeout, small-works-large-hangs, dies-at-a-round-number-of-minutes — and knowing which layer to look at.

## Experiment

The MTU black hole and NAT timeout need a specific network to reproduce faithfully, so this chapter's experiment is observational rather than a Go program. In the lab container:

```bash
ip link show                              # the MTU of each interface (lo is 65536, eth0 is 1500)
ip route                                  # the routing table; note the default gateway
ping -M do -s 1400 -c 2 <some host>       # DF set, 1400-byte payload; works if the path MTU allows
ping -M do -s 2000 -c 2 <some host>       # 2000-byte payload; "message too long" or silence past the MTU
tracepath <some host>                     # discovers the path MTU hop by hop
```

Predict, then look:

1. `ip link show lo` reports MTU 65536; `eth0` reports 1500. `xfer` runs far faster on the 65536 loopback for the same bytes. Using the packet-count argument above, estimate how many more packets a 64 MiB transfer needs at MTU 1500 than at 65536.
2. Find the MTU of a Kubernetes pod interface if you have a cluster (`kubectl exec ... -- ip link show eth0`). Is it 1500, or lower? If lower, what is the encapsulation, and what would happen to a service that sets `Don't Fragment` and sends 1500-byte packets into it?
3. `ping -M do` with increasing sizes until it fails: the largest that succeeds, plus 28 bytes of IP+ICMP header, is your path MTU. Compare it to the interface MTU.

## Exercises

1. **Debugging.** A service behind a newly-deployed service mesh (sidecar proxies, an overlay network) starts returning truncated large responses and hanging on some requests; small requests are fine. Name the mechanism, the one-line diagnostic that would confirm it, and the two possible fixes.
2. **Debugging.** Connections from a service's pool to an external payment API die after exactly 350 seconds of idle, with the next request failing on the dead connection. The API vendor changed nothing. What is between you and them, what is its likely idle timeout, and what setting on your side keeps the connection alive?
3. **Reasoning.** A per-IP rate limiter allows 100 requests/minute per source IP. A large customer sits behind a corporate NAT and all their traffic arrives from one IP. What happens, and how would you key the limiter instead (name what you would need from the request)?
4. **Estimation.** A cloud NAT gateway allows 64,000 concurrent connections per destination. A fleet of 200 instances each keeps a pool of 50 connections open to one external API. Are you close to the limit? What if each instance's pool grows to 400 under load?

## Common misconceptions

- **"IP delivers my data reliably."** IP delivers best-effort; TCP adds reliability on top. Every guarantee you rely on is an endpoint's work, not the network's.
- **"ICMP is just ping; blocking it is safe."** Blocking ICMP breaks Path MTU Discovery and produces silent hangs on large transfers. Allow at least "fragmentation needed" and "packet too big".
- **"The MTU is 1500 everywhere."** Tunnels, VPNs, and overlay networks reduce it. A wrong MTU assumption is a common, well-hidden performance and correctness bug.
- **"An idle connection stays open until someone closes it."** A NAT in the path drops idle mappings on its own timeout, silently. Keep-alive is what holds them.
- **"NAT is a home-router thing."** Cloud NAT gateways, Kubernetes node SNAT, and load balancers all do it, with connection limits and idle timeouts that become your outages.

## Interview perspective

Network-layer questions are usually diagnostic: "large responses hang but small ones work — why?" (PMTUD black hole), "idle connections die after a few minutes — why?" (NAT timeout; keep-alive), "why does one direction of traffic fail?" (asymmetric routing / stateful firewall). Strong answers name the mechanism and the signature; weak answers reach for "the network is flaky". Knowing that IP is best-effort and that everything else is endpoint work is the foundation the distributed-systems modules build on.

## Solution to the prediction

IP's four non-promises: delivery is **not reliable** (packets may be dropped), **not ordered**, **not free of duplicates**, and the payload is **not integrity-checked**. The 1 MB hang is a **PMTUD black hole**: a reduced path MTU (a tunnel or VPN) combined with a firewall dropping the ICMP "fragmentation needed" message. Small responses fit under the reduced MTU and are delivered; the first full-size segment of the large response exceeds it, is dropped silently, and TCP retransmits it into the same hole until it times out — no error, no completion. A 1 KB response fits either way, so it works.

## Summary

- IP is best-effort, connectionless, unreliable, unordered, and does not checksum the payload; reliability is TCP's job, by design (the end-to-end argument).
- Routing is hop-by-hop and best-effort; paths are asymmetric and can change; `localhost` is per-namespace; a blackhole is a silent drop.
- The MTU (1500 on Ethernet, lower in tunnels and overlays) governs throughput and, via a PMTUD black hole when ICMP is dropped, causes large transfers to hang while small ones work.
- NAT keeps per-connection state that expires on an idle timeout (keep-alive prevents the silent death), rewrites the source (breaking per-IP logic), and has connection limits that become outages at scale.
- The skill is reading the signature — hang vs. reset vs. timeout, small-works-large-hangs, dies-at-N-minutes — and knowing it is the environment, not your code.

## Further reading

- *TCP/IP Illustrated, Volume 1*, 2nd ed. — Fall & Stevens (book). Chapters 5 (the Internet Protocol), 7 (firewalls and NAT), 8 (ICMP), and 10 (UDP, fragmentation and path MTU) are the reference; dense and definitive.
- [Path MTU Discovery](https://www.rfc-editor.org/rfc/rfc1191) — [RFC 1191](https://www.rfc-editor.org/rfc/rfc1191) and [RFC 8899](https://www.rfc-editor.org/rfc/rfc8899) (PLPMTUD) (specs). Why the black hole happens and the modern packetization-layer approach that routes around dropped ICMP.
- [Kubernetes networking and MTU](https://docs.tigera.io/calico/latest/networking/configuring/mtu) — your CNI plugin's documentation (Calico, Cilium, etc.) (docs). The pod-network MTU and encapsulation overhead are documented per plugin and are a common source of overlay-network performance bugs.
