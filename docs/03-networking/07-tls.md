---
title: "TLS"
description: What the handshake costs in round trips and CPU, why TLS 1.3 resumption saves the CPU but not a round trip, what a certificate actually proves, ALPN, and the mTLS and rotation basics that Module 19 builds on.
---

# TLS

A team enables TLS on an internal service and throughput drops by half; they conclude "encryption is expensive" and consider turning it off. A different team turns on session resumption expecting requests to speed up across a region and sees no change in latency at all. A third can't understand why their service accepts a certificate that is expired, or for the wrong hostname, in one code path but not another — the difference is one line of config nobody flagged.

TLS is the stage in Chapter 1's request path that cost ~3.8 ms on loopback and dominates a fresh connection's setup, and it is the security foundation [Module 19](../19-security/index.md) builds on. This chapter is what it costs (in round trips and in CPU, measured), what resumption does and does not save, what a certificate proves and how verification goes wrong, and the service-to-service (mTLS) basics. The goal is that "TLS is slow" and "just skip verification" both become claims you can price and refute.

:::tip[Predict first]
A TLS 1.3 handshake and a TLS 1.2 handshake, on a fresh connection over an 80 ms-RTT link: how many round trips does each add on top of the TCP handshake, and how much wall-clock time? Then: session resumption. Over TLS 1.3, how many round trips does resumption save versus a full TLS 1.3 handshake — and if the answer is "zero", what *does* resumption save?
:::

## What TLS provides, and where it sits

TLS gives three things over a TCP connection: **confidentiality** (an eavesdropper cannot read the bytes), **integrity** (a tamperer cannot modify them undetected), and **authentication** (you are talking to who you think — at least the server, and with mTLS both ends). It sits between TCP and the application: the handshake runs after the TCP connection is established (Chapter 1's trace: `connect done` then `TLS start`), and once it completes, the application's bytes are encrypted records over the same stream. HTTP-over-TLS is HTTPS; the same TLS wraps gRPC, database connections, and anything else.

The version matters more than most other TLS details for a backend engineer: **TLS 1.3** (2018) is the one to design for; **TLS 1.2** is still common and the fallback; anything older is deprecated and should be refused. The difference is not academic — it is a round trip, below.

## The handshake: round trips and CPU

The handshake does two expensive things: a **key exchange** (agree on a shared secret over a public channel, via an ephemeral Diffie-Hellman on an elliptic curve) and **authentication** (the server proves its identity with a certificate the client verifies). The round-trip cost differs by version:

- **TLS 1.2**: two round trips. ClientHello → ServerHello + certificate → client key exchange → server finished. Data flows after 2 RTT of TLS, on top of TCP's 1 RTT — **3 RTT total** before the first request byte.
- **TLS 1.3**: one round trip. The client sends its key-exchange guess in the ClientHello; the server responds with everything needed; the client can send application data with its first reply. **1 RTT of TLS**, on top of TCP's 1 RTT — **2 RTT total**. (And **0-RTT** resumption exists, sending data in the very first packet using a cached key — with a replay caveat that makes it unsafe for non-idempotent requests, so it is used carefully. Go's `crypto/tls` doesn't offer it over TCP.)

Measured, `projects/labs/03-networking/tlsbench`, first on loopback (RTT ≈ 0, so this isolates the *CPU* cost) and then with 25 ms each way (50 ms RTT, isolating the *round-trip* cost):

```
== handshakes, loopback (CPU only) ==
1) full handshake (no session)    3.07ms   version=TLS 1.3 suite=TLS_AES_128_GCM_SHA256 resumed=false
2) resumed (session ticket)          3ms   version=TLS 1.3 resumed=true
3) resumed again                  2.68ms   version=TLS 1.3 resumed=true
   plaintext TCP connect alone      100µs

== handshakes, 50 ms RTT ==
1) full handshake (no session)  105.85ms   resumed=false
2) resumed (session ticket)      104.5ms    resumed=true
3) resumed again                 105.1ms    resumed=true
```

Two things fall out, and the second is the answer to the prediction and to the "resumption did nothing" incident.

**On loopback, TLS 1.3 costs ~3 ms of CPU** where a plain TCP connect costs 0.1 ms — the handshake is ~30× the connect, and it is compute (the elliptic-curve key exchange and, on a full handshake, certificate parsing and signature verification), not network. This is the ~3.8 ms Chapter 1 saw. Read the 3 ms as an upper limit: these are the first handshakes of a fresh process, and client and server share the machine. In a warmed-up process, 2,000 handshakes in a row cost 1.6 ms of CPU each *for both ends together* with an ECDSA certificate, and 3.3 ms with RSA-2048, where the server's signature is the expensive part (Go 1.26.6, Ryzen 7 5800U on battery power, the TCP connection subtracted). So calculate with 1 to 3 ms per handshake on a server. It is per *connection*, not per request, which is (again) why connection reuse matters: amortized over many requests on a kept-alive connection, the handshake cost approaches zero per request.

**At 50 ms RTT, the full and resumed handshakes both cost ~104 ms — resumption saved no round trip.** This is because TLS 1.3's *full* handshake is already 1-RTT, and resumption is also 1-RTT; the ~100 ms is TCP (1 RTT = 50 ms) plus TLS (1 RTT = 50 ms), the same for both. Resumption over TLS 1.3 does **not** save a round trip — it saves the *CPU* of the full handshake (the loopback numbers: 3.07 ms → 2.68 ms, because a resumed handshake skips the certificate and its signature). How much that is depends on the certificate: in the warmed-up process, resumption saves about 10% with ECDSA and more than half with RSA. The key exchange is done again in both cases. The round-trip saving people attribute to resumption was the **TLS 1.2** story (2-RTT full → 1-RTT resumed); in 1.3 the full handshake already captured that saving, and only **0-RTT** early data saves a further round trip (at the replay risk). So the "resumption did nothing to latency" team was right to see no change on an RTT-dominated path — they were on 1.3, where resumption's benefit is CPU, and their path was network-bound. **This is exactly the kind of claim the curriculum wants you to be able to price: resumption helps, but know whether your bottleneck is the CPU it saves or the round trip it does not.**

## The bulk cost: cheaper than folklore

Once the handshake is done, encrypting the actual data is cheap on modern CPUs, because AES has hardware instructions (AES-NI). Measured, `tlsbench` bulk throughput, 256 MiB over loopback:

```
plaintext    3269 MB/s
TLS 1.3      1815 MB/s
```

TLS ran at ~55% of plaintext here — but this is loopback, where the memory-copy-bound plaintext number is unusually high and the comparison exaggerates TLS's share; on a real network link (where the link, not the CPU, is the bottleneck) the encryption overhead is typically a few percent of CPU and invisible in throughput. So the "TLS halved our throughput" incident is almost never the *encryption* — it is the **handshake** cost being paid per request because connections are not being reused (the real fix is Chapter 11's pool, not disabling TLS), or a configuration forcing a slow cipher, or the handshake CPU showing up as latency on a connection-churning client. The instinct "encryption is expensive, turn it off" is almost always wrong; the expensive part is the handshake, and the fix is reuse.

## What a certificate proves

A certificate binds a **public key** to an **identity** (a hostname, or a set of them via Subject Alternative Names), signed by a **Certificate Authority** the client trusts. Verification, which the client does during the handshake, checks:

1. **Chain of trust** — the certificate is signed by an intermediate CA, signed by (eventually) a root CA in the client's trust store. The server sends its certificate *and* the intermediates; a server that forgets to send the intermediates produces the maddening "works in my browser (which cached the intermediate), fails in my Go client (which did not)" bug.
2. **Validity period** — not expired, not not-yet-valid. Expired certificates are a top cause of outages precisely because they are a *time bomb*: everything works until the exact moment of expiry, then every connection fails at once. (Automated rotation, below, exists for this.)
3. **Hostname match** — the name being connected to is in the certificate's SANs. This is what stops a valid certificate for `evil.com` being accepted for `bank.com`.
4. **Revocation** (in principle) — the certificate has not been revoked (via CRL or OCSP). In practice revocation checking is weak and often skipped, which is why short-lived certificates (rotate often, so revocation matters less) are the modern direction.

The third opening incident — a service accepting an expired or wrong-host certificate in one path — is almost always `InsecureSkipVerify: true` in a `tls.Config` somewhere, which turns *all* of this off. It is the TLS equivalent of turning off the type checker: it makes the "x509: certificate signed by unknown authority" error go away, and it makes TLS's authentication guarantee vanish entirely, leaving only encryption against a passive eavesdropper and no protection against an active man-in-the-middle. It appears in test code and metastasizes into production. [Module 19](../19-security/04-service-identity.md#the-other-direction) treats this as the security hazard it is; here the point is mechanical: verification is what makes the "authentication" in TLS real, and skipping it silently is a one-line removal of a core guarantee. (The lab's `tlsbench` and `httptrace` use `InsecureSkipVerify` *because* they use throwaway self-signed certs for a local experiment — a legitimate use that must never cross into anything real.)

## ALPN: negotiating the protocol inside the handshake

**Application-Layer Protocol Negotiation** is a TLS extension that lets client and server agree, *during* the handshake, on the application protocol — `h2` for HTTP/2, `http/1.1` for HTTP/1.1. This is why HTTP/2 "just works" over HTTPS without an extra negotiation round trip (Chapter 9): the client offers `h2, http/1.1` in the ClientHello, the server picks, and the handshake that was happening anyway carries the decision. It is also how a server multiplexes HTTP/2 and HTTP/1.1 clients on one port. For a backend engineer the practical consequence is that HTTP/2 requires TLS in practice (browsers only do h2 over TLS; ALPN is how it is selected), and a TLS config that omits `h2` from its `NextProtos` silently forces HTTP/1.1. A Go client has the same trap in another place: as soon as you give an `http.Transport` your own `TLSClientConfig` or `DialContext`, it speaks only HTTP/1.1 unless you also set `ForceAttemptHTTP2: true` (**[Implementation detail]**, Go 1.26).

## mTLS: authenticating both ends

Ordinary TLS authenticates the *server* to the client. **Mutual TLS** authenticates the *client* to the server as well: the client also presents a certificate, and the server verifies it against a CA it trusts. This is the standard way services authenticate *each other* in a zero-trust network — instead of "trust anything on the internal network" (the flat-network assumption Module 19 dismantles), each service has an identity (a certificate), and connections are authenticated both ways by cryptography. It is the mechanism under service meshes (Istio, Linkerd) and SPIFFE/SPIRE workload identity ([Module 19](../19-security/04-service-identity.md)). In Go it is a `tls.Config` with `ClientAuth: tls.RequireAndVerifyClientCert` and a `ClientCAs` pool on the server, and a client certificate on the caller.

The operational cost of mTLS, and the reason it is a discipline rather than a checkbox, is **certificate rotation**. Every service has a certificate; certificates expire; and a fleet of hundreds of services each with a certificate is hundreds of expiry time bombs. The whole edifice depends on *short-lived certificates that are rotated automatically* — issued for hours or days, renewed continuously by an agent (SPIRE, cert-manager, the mesh's control plane), so that a compromised key is useful only briefly and no human is in the loop to forget a renewal. A service that does mTLS with a manually-issued year-long certificate has built the mechanism and kept the outage. [Module 19](../19-security/04-service-identity.md#certificates-that-expire-while-the-program-runs) covers the identity and rotation machinery; the point here is that TLS's authentication guarantee, extended to both ends, is only as good as the rotation that keeps the certificates valid.

## What breaks this design

- **Handshake cost paid per request** — connections not reused; TLS setup shows up as latency, mistaken for "encryption is slow". Fix with the pool (Chapter 11), not by disabling TLS.
- **Certificate expiry** — a synchronized, fleet-wide, instant outage at the expiry moment; only automated short-lived rotation prevents it.
- **Missing intermediate certificates** — server does not send the chain; some clients fail, others (with cached intermediates) succeed — an intermittent, client-dependent bug.
- **`InsecureSkipVerify` in production** — authentication silently gone; a man-in-the-middle is undetectable. Grep for it.
- **Wrong TLS version or cipher forced** — an old config pinning TLS 1.2 or a slow cipher costs a round trip and CPU; ALPN omitting `h2` silently disables HTTP/2.
- **Revocation is weak** — a compromised certificate stays trusted until expiry; short lifetimes are the mitigation, which is why rotation is the real security control.

## Experiment

The claim under test: *TLS 1.3 full and resumed handshakes are both 1-RTT (resumption saves CPU, not a round trip); bulk encryption is cheap; the handshake dominates a fresh connection.*

```bash
# lab container, --cap-add NET_ADMIN
go run ./03-networking/tlsbench                                   # loopback: CPU cost, resumption CPU saving
tc qdisc add dev lo root netem delay 25ms; go run ./03-networking/tlsbench; tc qdisc del dev lo root
openssl s_client -connect example.com:443 -tls1_3 </dev/null 2>&1 | grep -E 'Protocol|Cipher|Verify'
openssl s_client -connect example.com:443 </dev/null 2>&1 | openssl x509 -noout -dates -subject -ext subjectAltName
```

Predict, then look:

1. On loopback the full handshake was 3.07 ms and resumed 2.68 ms; at 50 ms RTT both were ~104 ms. Explain why the RTT case shows no resumption benefit and the loopback case shows a small one — what does each isolate?
2. Point `tlsbench -url` (via `httptrace` from Chapter 1) at a real HTTPS host over the internet and at the in-process server. How much of the fresh-connection time is TLS in each, and how much is round trips vs. CPU?
3. Use `openssl s_client` against a host that forgets its intermediate (or against your own server configured without the chain) and against one that includes it. What does `Verify return code` say in each?

## Exercises

1. **Debugging.** Enabling TLS on an internal RPC path halved its throughput. A profile shows time in TLS handshake code, not in encryption, and the connection count is high. Diagnose, and give the fix that keeps TLS and recovers the throughput.
2. **Reasoning.** A team wants to speed up a cross-region API (90 ms RTT) and enables TLS 1.3 session resumption. Predict the latency change and explain it. What *would* save a round trip, and what is the risk of that option for a POST?
3. **Debugging.** About one in four connections of a Go service to a partner API fails with "certificate signed by unknown authority". In the browser the site always works, and the one `curl` that somebody tried from the same host worked as well. Name the most likely cause, explain both observations, and say how you would confirm it with `openssl s_client` when the name has four addresses.
4. **Design.** You are introducing mTLS between 200 internal services. List what you need beyond "put a certificate on each service" — specifically the certificate lifetime, the rotation mechanism, and what happens to a service whose certificate expires. Why is a one-year manual certificate the wrong choice?

## Common misconceptions

- **"TLS encryption is expensive."** Bulk AES is a few percent of CPU with AES-NI, invisible on a network-bound link. The cost is the *handshake*, per connection; reuse amortizes it.
- **"Session resumption speeds up requests."** Over TLS 1.3 it saves handshake CPU, not a round trip (the full 1.3 handshake is already 1-RTT). Only 0-RTT saves a round trip, with a replay caveat.
- **"`InsecureSkipVerify` just ignores a cert warning."** It removes TLS's authentication entirely, leaving no protection against an active man-in-the-middle. Never in production.
- **"It works in my browser, so the cert is fine."** Browsers cache intermediate certificates; a server that omits the chain fails clients that did not cache them. Test with a fresh client.
- **"mTLS is done once you put certs on the services."** mTLS is a rotation discipline; without short-lived, auto-rotated certificates it is a fleet of synchronized expiry outages.

## Interview perspective

TLS questions probe whether you can price it: "is TLS going to slow us down?" (handshake per connection, not encryption; reuse; numbers), "what does a certificate prove and how does verification fail?" (chain, expiry, hostname; missing intermediates; `InsecureSkipVerify`), "how do services authenticate each other?" (mTLS and why rotation is the hard part — a bridge to Module 19). Strong answers separate the handshake cost from the bulk cost and know that TLS 1.3 resumption is a CPU saving, not a round-trip one.

## Solution to the prediction

TLS 1.2 adds **2 round trips** on top of TCP's 1 (3 RTT total, ~240 ms at 80 ms RTT); TLS 1.3 adds **1 round trip** (2 RTT total, ~160 ms). Session resumption over TLS 1.3 saves **zero round trips** versus a full 1.3 handshake, because the full handshake is already 1-RTT — what resumption saves is the **CPU** of the full handshake (skipping the certificate and its signature), measured as 3.07 ms → 2.68 ms on loopback. Only 0-RTT early data saves a further round trip, at the cost of replay risk.

## Summary

- TLS provides confidentiality, integrity, and authentication over TCP; design for TLS 1.3 (1-RTT handshake) and treat 1.2 (2-RTT) as the fallback.
- The handshake costs a round trip (or two, in 1.2) and 1 to 3 ms of CPU per connection, measured; bulk encryption is a few percent of CPU with AES-NI. "TLS is slow" is the handshake paid per request — fix with connection reuse, not by disabling TLS.
- TLS 1.3 resumption saves handshake CPU, not a round trip (the full 1.3 handshake is already 1-RTT); only 0-RTT saves a round trip, with replay risk.
- A certificate binds a key to a hostname, signed up a chain to a trusted root; verification checks chain, validity, hostname, (weakly) revocation; `InsecureSkipVerify` removes all of it; missing intermediates cause client-dependent failures; expiry is a synchronized outage.
- ALPN negotiates h2/http1.1 inside the handshake; mTLS authenticates both ends and is only as sound as its automated short-lived-certificate rotation ([Module 19](../19-security/04-service-identity.md)).

## Further reading

- [High Performance Browser Networking](https://hpbn.co/) — Ilya Grigorik (book, free online). The TLS chapter's handshake-latency diagrams are the clearest treatment of the round-trip costs and why reuse matters.
- [RFC 8446 (TLS 1.3)](https://www.rfc-editor.org/rfc/rfc8446) — the specification (spec). The introduction and the handshake overview explain the 1-RTT and 0-RTT flows and the security rationale for each change from 1.2.
- [Package `crypto/tls`](https://pkg.go.dev/crypto/tls) — Go documentation (docs). `tls.Config`'s fields — `MinVersion`, `NextProtos`, `ClientAuth`, `ClientCAs`, `InsecureSkipVerify`, `ClientSessionCache` — are every knob in this chapter; read them before configuring a production server.
