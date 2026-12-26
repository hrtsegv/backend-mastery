---
title: "Every service had a certificate, and the newsletter paid out money"
sidebar_label: Service identity
description: "mTLS proves who is calling, and nothing else. Six ways to configure a server against six clients: only one lets in just the right one. Plus: a client that believes every certificate of its own company, certificates that expire while the program runs, open connections that outlive them, and what a short lifetime costs."
---

# Every service had a certificate, and the newsletter paid out money

*This story is constructed. The connections are real, and are made below.*

"We have zero trust now," says the slide. Every service has a certificate from the company's own CA, and every connection is checked on both sides. `payments` refuses everybody without a certificate.

The newsletter service has a hole in its template engine. Somebody gets in, finds the newsletter's certificate next to the program, and sends a request to `payments`: pay €9,000 to this account. `payments` checks: a certificate, from our CA, not expired. It pays.

The check asked "are you one of us?", and never "are you *the one* who may do this?"

:::tip[Predict first]
A server in Go has five levels for `ClientAuth`, from `NoClientCert` to `RequireAndVerifyClientCert`. Six clients try to connect: `payments` (the right one), the newsletter with a certificate from the same CA, `payments` with a server certificate, an expired one, one from a foreign CA with the name "payments", and one without a certificate. Which of the five levels lets in only the right one?
:::

## What a certificate says

A certificate says: "whoever has the private key for this public key is called X. Signed: the CA." It doesn't say that X is good, that X may do anything, or that nobody has stolen the key.

In [Module 3](../03-networking/07-tls.md), only the server showed a certificate. With **mTLS**, the client shows one as well. Now both know the other one's name, and that's *all* they know.

## Six clients, six servers

`mtlslab` opens real TLS connections. "In" means that the client got an answer:

| Client | None | Request | Any | If given | Verify | + name |
|---|:-:|:-:|:-:|:-:|:-:|:-:|
| `payments` | in | in | in | in | in | in |
| Newsletter, same CA | **IN** | **IN** | **IN** | **IN** | **IN** | · |
| `payments`, server cert | **IN** | **IN** | **IN** | · | · | · |
| `payments`, expired | **IN** | **IN** | **IN** | · | · | · |
| "payments", foreign CA | **IN** | **IN** | **IN** | · | · | · |
| No certificate | **IN** | **IN** | · | **IN** | · | · |

The columns are the values of `tls.Config.ClientAuth`. The last one is `RequireAndVerifyClientCert` with four more lines.

**`RequireAnyClientCert` is the trap.** It demands a certificate and doesn't check it. Anybody can write one for themselves in a second, with any name. The value is there for programs that check in their own way.

**And no value of `ClientAuth` looks at the name.** Go can't know who may call you. You have to say it:

```go
cfg := &tls.Config{
	Certificates: []tls.Certificate{own},
	ClientAuth:   tls.RequireAndVerifyClientCert,
	ClientCAs:    pool, // only our CA, not the system's list
	VerifyConnection: func(s tls.ConnectionState) error {
		for _, id := range s.PeerCertificates[0].URIs {
			if allowed[id.String()] {
				return nil
			}
		}
		return errors.New("not on the list")
	},
}
```

`VerifyConnection` is called for every connection, also for resumed ones. `VerifyPeerCertificate` isn't **[Guaranteed: `crypto/tls` documentation]**.

On a server with several endpoints, the list belongs one level higher: in the handler, `r.TLS.PeerCertificates[0]` says who's calling, and then it's a question of permissions like any other ([Chapter 5](./05-authorization.md)). TLS answers *who*. Your program answers *may they*.

### The other direction

Who checks the server? The client, normally by the host name. Here are three clients that all want to talk to `invoices`:

| Server | Default | `InsecureSkipVerify` | Skip + chain checked |
|---|:-:|:-:|:-:|
| `invoices` | in | in | in |
| Newsletter, same CA | · | **IN** | **IN** |
| `invoices`, expired | · | **IN** | · |
| "invoices", foreign CA | · | **IN** | · |

The third column is found in many code bases. Somebody had trouble with host names, switched off the check, and wrote their own in `VerifyPeerCertificate`, which verifies the chain. The name is what they left out. So every service in the company can pretend to be every other one.

If names are your problem, set `ServerName` to what the certificate says. Then everything else stays on.

## Whose certificate is this, and who gave it to them?

There's a hen-and-egg question behind all this. How does a new instance of `payments` prove to the CA that it's `payments`, before it has a certificate? If the answer is "with a password in the configuration", you've only moved the problem.

The answer that works: **somebody who can see the instance vouches for it.** The platform has started the process, so it knows what it is.

- **SPIFFE** is a standard for this. An identity is a URI such as `spiffe://shop.example/payments`, and it's in the certificate. An agent on each machine looks at the process that asks (which container, which service account, which image), and gives it a short-lived certificate over a local socket. The program never sees a password. SPIRE is the implementation.
- **Kubernetes** gives each pod a signed token for its service account: with an audience, for an hour, exchanged automatically.
- **Cloud providers** have the same for their own services ("workload identity"), and accept tokens of others: your CI pipeline shows the token that its platform has signed, and gets rights for 15 minutes, without a stored password.

All three follow the same rule: **identity comes from where something runs, not from what it knows.** What it knows can be copied.

## Certificates that expire while the program runs

Short lifetimes are good, because a stolen key soon becomes worthless. They have a price, and it's paid at night. `mtlslab` turns the clock forward. Certificates live for an hour:

| Situation | Result |
|---|---|
| Certificate loaded at the start, new connection | works |
| … two hours later | `certificate has expired` |
| `GetCertificate`, two hours later | works |
| Client's certificate has expired: *new* connection | refused |
| Client's certificate has expired: **open** connection | **works** |
| CA taken off the list: *new* connection | refused |
| CA taken off the list: **open** connection | **works** |

**The first pair is the usual outage.** The file on the disk was renewed long ago, and the program still has the old one in memory. Load it when it's needed:

```go
// The file is looked at for each handshake, and read if it has changed.
cfg.GetCertificate = func(*tls.ClientHelloInfo) (*tls.Certificate,
	error) {
	return files.Current() // looks at the file's time of change
}
// For the client side: GetClientCertificate.
```

**The last pair is the unpleasant surprise.** TLS checks at the handshake, and never again. A connection that's been open since Tuesday still works on Friday, with a certificate that expired on Tuesday, or from a CA that you no longer trust. With HTTP/2 between services, connections that live for days are normal.

If "we've blocked this service" has to mean something, then limit the age of connections. In gRPC that's `MaxConnectionAge`; for `net/http`, close idle connections and let the server send a `Connection: close` or a GOAWAY every so often. An hour is a good start.

## How short should they live?

5,000 services, and each renews after half of the lifetime:

| Lifetime | Signatures per hour | Stolen key works for | CA may be down for |
|---|---:|---|---|
| 90 days | 5 | 90 days | 45 days |
| 7 days | 60 | 7 days | 3.5 days |
| 24 h | 417 | 24 h | 12 h |
| 1 h | 10,000 | 1 h | **30 min** |

The last column is the one that's missing in most plans. With one hour, **the CA is a part of your production**: if it's down for longer than 30 minutes, all services stop, within the same half hour. That's a dependency for everything, with a worse failure than nearly any other ([Module 17](../17-reliability/03-failure-domains.md)).

**[Common practice]** 24 hours inside, renewed after 12. Then somebody has time to get up. Spread the renewals, or 5,000 services come at the same minute ([Module 9](../09-caching/06-stampedes-and-hot-keys.md)).

The public world is going the same way. Certificates for websites may be valid for at most 200 days since March 2026, and the limit falls to 100 days in March 2027 and to 47 days in March 2029. Whoever still renews by hand will notice.

And revocation lists? In practice, hardly any client looks. Go's `crypto/x509` doesn't check them on its own **[Implementation detail: Go 1.26]**. A short lifetime *is* the revocation.

## Let a proxy do it: the service mesh

In a mesh, a proxy next to each service does all of this: certificates, renewal, encryption, and a list of who may call whom. Your program speaks plain HTTP with its neighbor.

| You get | You pay |
|---|---|
| The same rules for all languages | a proxy per instance: memory, CPU, some latency per hop |
| Renewal without a line of code | one more system that can fail, for everything at once |
| "Who calls whom" as a picture | the program learns the caller from a **header** |
| Rules in one place | rules far from the code: who reviews them? |

The third row on the right is important. If your program believes a header like `X-Forwarded-Client-Cert`, then it mustn't be reachable past the proxy, and the proxy has to delete this header if it comes from outside. Otherwise the identity is a text field.

**[Common practice]** With three services in Go, write the 30 lines yourself. With 200 services in five languages, take a mesh, and have a team for it. In between, look at your platform first: often it can do half of it already.

## Signed tokens instead of mTLS

mTLS ends at the next TLS endpoint. If there's a load balancer between two services that opens the connection, `payments` sees the load balancer's certificate. Then you need an identity *in the message*: a token for exactly this receiver (`aud`), valid for minutes, or a signature over the request (RFC 9421).

It's also what you need for the second question: `payments` knows that `orders` is calling. But *on whose behalf*? Pass on both: who's calling, and for whom. RFC 8693 (token exchange) describes how one makes a new token for the next service out of the customer's, with less rights than before.

## What breaks this design?

- **One CA for everything.** Test and production, employees' laptops and services. Then `ClientCAs` lets in all of them, and only your list of names is left. Separate CAs per environment.
- **The key next to the program.** Whoever can read files on the machine has the identity. Short lifetimes limit how long, not whether.
- **The CA itself.** Whoever has its key can be anybody. Keep the root offline, and work with an intermediate.
- **Clocks.** `NotBefore` is *now*, and the other machine is 90 seconds behind. Date certificates back by some minutes.
- **The health check.** The orchestrator has no certificate. So somebody opens a second port without mTLS, and one day a real endpoint is on it.

## Experiment

```bash
cd projects/labs
go run ./19-security/mtlslab     # one second
```

1. Give the newsletter a certificate that contains *two* URIs, its own and that of `payments`. Who gets in? What does this say about the CA?
2. Take `VerifyPeerCertificate` instead of `VerifyConnection` for the list of names, and switch on session resumption. Is the list checked for the second connection?
3. Change the renewal point to two thirds of the lifetime. How do the last two columns of the fleet table change? Which one do you care about?

## Exercises

1. **Incident.** At 03:00, all calls to `payments` fail with `certificate has expired`. The file on the disk is valid until next week. What do you do in the first five minutes? What do you change on the next day?
2. **Calculation.** 800 services, lifetime 6 hours, renewal after a third. How many signatures per hour? How long may the CA be down?
3. **Design.** Your CI pipeline has to deploy to production. Today, a key for the cloud account is stored in its settings. Describe the way without a stored key. *Who* vouches for *what*, and which condition do you check, so that a pull request from a fork can't deploy?
4. **Decision.** Twelve services, all in Go, one team, Kubernetes. A mesh, own code, or network policies only? Say what you'd do when it's 60 services.

## Common misconceptions

- **"mTLS means that only allowed services get in."** It means that you know who's asking.
- **"Zero trust is a product."** It's the sentence "the network you're in proves nothing", and work.
- **"The certificate was revoked, so it doesn't work any more."** For whoever looks at the list. And not for open connections.
- **"`InsecureSkipVerify` is OK internally."** Then TLS protects you from people who listen, and not from those who answer.

## Interview perspective

"How do services authenticate to each other?" Begin with the two halves: *who are you* (a certificate or a signed token from the platform) and *what may you do* (a list on the side of the receiver). Then name one problem of everyday operations: renewal without a restart, or the CA as a dependency. The question "and how does the service get its first certificate?" separates those who have done it from those who have read about it. The platform vouches for it.

## Solution to the prediction

**None.** Even `RequireAndVerifyClientCert` lets in the newsletter. The check of the name is your own code.

## Summary

mTLS gives both sides a name that's hard to forge. What this name may do is decided by the receiver, with a list. Identity should come from the platform that has started the process, not from a password. Certificates should live for about a day, be renewed at half-time and be read again without a restart, and connections shouldn't live longer than they do. Remember what a very short lifetime makes of your CA: a part of production.

## Further reading

- [SPIFFE concepts](https://spiffe.io/docs/latest/spiffe-about/spiffe-concepts/) (type: documentation). Identity, SVID, workload API on one page.
- [`crypto/tls`: Config](https://pkg.go.dev/crypto/tls#Config) (type: documentation). Read the comments of `ClientAuth`, `VerifyConnection` and `GetCertificate`.
- [Ballot SC-081v3](https://cabforum.org/2025/04/11/ballot-sc081v3-introduce-schedule-of-reducing-validity-and-data-reuse-periods/) — CA/Browser Forum (type: decision). The timetable down to 47 days.
- [RFC 8705: OAuth 2.0 Mutual-TLS](https://www.rfc-editor.org/rfc/rfc8705) (type: standard). Tokens that only work together with a certificate.
