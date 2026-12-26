---
title: "Please call this webhook: 169.254.169.254"
sidebar_label: SSRF
description: "A service that calls addresses from customers can be sent to its own inside. 15 addresses against 7 defenses: forbidden words let 9 through, looking up and checking 5, a check at the moment of connecting 3 or none. Plus: names that change between two looks, and what error messages tell."
---

# Please call this webhook: 169.254.169.254

*This story is constructed. The attacks are carried out below.*

Customers can enter an address that's called when an invoice is paid. There's a button "Test", which shows the answer. A customer enters `http://169.254.169.254/latest/meta-data/iam/security-credentials/worker`, and clicks.

At this address, a cloud machine learns about itself: its name, its network, and the login data for its role. It's only reachable from the machine. The machine asked itself, politely, and the button showed the answer.

This is called *server-side request forgery*. In 2019, Capital One lost the data of about 100 million people in this way: a request through a misconfigured firewall to the metadata service, the credentials of a role that could read far too much, and then the storage.

:::tip[Predict first]
The team reacts: it forbids `localhost`, `127.0.0.1`, `169.254.169.254` and addresses that begin with `10.` or `192.168.`. We try 15 addresses that lead to the inside. (a) How many get through? (b) A better version looks up the name first, checks the IP address, and then makes the request, also for redirects. How many now? (c) At which moment do you have to check so that none gets through?
:::

## Why is this so difficult?

Your service is in a place where others aren't: behind the firewall, with access to databases, admin pages and the metadata service. If somebody may tell it where to send a request, they've borrowed this place.

There are more such features than you think: webhooks, "import from URL", link previews, profile pictures by address, PDF converters that load images, SVG and XML files with links, OpenID configurations that are loaded from an address, and proxies.

The task sounds simple: "only public addresses". Between the text of an address and the connection, though, there are five steps, and each can change the target:

```mermaid
flowchart LR
    T["text of the URL"] --> P["parse"] --> N["look up the name"] --> C["connect"] --> R["redirect?"]
    R -->|yes| P
    P -.- p1["user@host, short forms"]
    N -.- n1["different answer each time"]
    C -.- c1["0.0.0.0, NAT64"]
```

## 15 addresses, 7 defenses

`ssrflab` has a small world with an outside and an inside. No request leaves the computer. The defenses:

1. **Words:** a list of forbidden texts
2. **IP in the URL:** if there's an IP address in it, it must be public
3. **Look up:** look up the name, check the address, then make the request
4. **… and redirects:** the same before each redirect
5. **At connect:** the check sits in the connection itself, with the usual functions (`IsPrivate`, `IsLoopback`, `IsLinkLocalUnicast`)
6. **At connect, complete:** the same, with all special ranges
7. **List:** only `partner.example`

| Address | 1 | 2 | 3 | 4 | 5 | 6 | 7 |
|---|:-:|:-:|:-:|:-:|:-:|:-:|:-:|
| `localhost` | · | **IN** | · | · | · | · | · |
| `169.254.169.254` | · | · | · | · | · | · | · |
| `10.0.0.5` | · | · | · | · | · | · | · |
| `LOCALHOST.` | **IN** | **IN** | · | · | · | · | · |
| `partner.example@127.0.0.1` | · | · | · | · | · | · | · |
| `[::1]` | **IN** | · | · | · | · | · | · |
| `[::ffff:127.0.0.1]` | · | · | · | · | · | · | · |
| `0.0.0.0` | **IN** | **IN** | **IN** | **IN** | **IN** | · | · |
| `127.1` | **IN** | **IN** | · | · | · | · | · |
| `2130706433` | **IN** | **IN** | · | · | · | · | · |
| `100.100.100.200` | **IN** | **IN** | **IN** | **IN** | **IN** | · | · |
| `[64:ff9b::a9fe:a9fe]` | **IN** | **IN** | **IN** | **IN** | **IN** | · | · |
| A name that leads inside | **IN** | **IN** | · | · | · | · | · |
| A redirect to the inside | **IN** | **IN** | **IN** | · | · | · | · |
| A name that changes | · | · | **IN** | **IN** | · | · | · |
| **Got inside, of 15** | **9** | **9** | **5** | **4** | **3** | **0** | **0** |

### Words don't work

There are too many ways to write an address. `127.1` and `2130706433` are both 127.0.0.1. `::ffff:127.0.0.1` is the same in IPv6. `LOCALHOST.` with capital letters and a dot at the end is still localhost.

And it depends on how your program was built. The lab asks for the same four texts twice, with Go's own resolver and with that of the C library (`netdns=cgo`):

| | Go's resolver | C library | `netip.ParseAddr` |
|---|---|---|---|
| `127.1` | unknown | **127.0.0.1** | refuses it |
| `2130706433` | unknown | **127.0.0.1** | refuses it |
| `0x7f.1` | unknown | **127.0.0.1** | refuses it |

The check with `netip.ParseAddr` says "that's not an IP address, so it's a name", and the C library makes 127.0.0.1 out of it. **Two programs have read the same text differently.** You'll meet this again in the [next chapter](./10-two-parsers.md).

### Two looks at a name

Defense 4 looks good: look up, check, and also for redirects. The last row gets through. Its DNS server belongs to the attacker, and says that the answer is valid for 0 seconds. At the first question, it says `203.0.113.66`, which is public. At the second, a few milliseconds later, when the HTTP client asks: `127.0.0.1`. This is called **DNS rebinding**.

It's a race between checking and using, as you know it from files and databases. The answer is also the same: check *what you use*, not something that you looked at before.

### Check at the moment of connecting

In Go, there's a place for this: `net.Dialer.Control` is called when the address has been looked up and the socket exists, right before `connect`. What it sees is the real address, whatever name, redirect or notation led there.

```go
// Client for addresses that strangers have entered.
func Outside() *http.Client {
	d := &net.Dialer{
		Timeout: 3 * time.Second,
		Control: func(_, addr string, _ syscall.RawConn) error {
			a, err := netip.ParseAddrPort(addr)
			if err != nil {
				return err
			}
			if !public(a.Addr().Unmap()) || a.Port() != 443 {
				return errNotAllowed
			}
			return nil
		},
	}
	return &http.Client{
		Timeout:   5 * time.Second,
		Transport: &http.Transport{DialContext: d.DialContext},
	}
}
```

One thing is easy to miss: a `Transport` of your own has no proxy. `http.DefaultTransport` uses `HTTP_PROXY` from the environment, and then your dialer sees the address *of the proxy*, not that of the target.

### What's public?

`IsPrivate`, `IsLoopback` and `IsLinkLocalUnicast` sound complete, and let three addresses through:

- `0.0.0.0` — on Linux, a connection to it reaches your own machine.
- `100.100.100.200` — the metadata service of another cloud provider. The range `100.64.0.0/10` isn't "private" for Go, but it isn't public either.
- `64:ff9b::a9fe:a9fe` — an IPv6 address with 169.254.169.254 inside it. In a network with NAT64, a translator turns it back.

So the other way round: `IsGlobalUnicast`, not private, and none of the special ranges. The lab has the list. It isn't long: `0.0.0.0/8`, `100.64.0.0/10`, `192.0.0.0/24`, `198.18.0.0/15`, `240.0.0.0/4`, and for IPv6 `64:ff9b::/96`, `64:ff9b:1::/48`, `2002::/16`, `2001::/32`. Add the public addresses of your *own* services, as somebody might have opened them only for your network.

## A list, if you can

The last column needs no knowledge about IP ranges. If your service only ever talks to five partners, then allow these five. It's the best defense, and it fits more often than people think: payment providers, mail, the login service.

For the rest (webhooks to anywhere), take a **proxy for outgoing requests**. The services that call foreign addresses are in a network from which nothing else is reachable: not the database, not the metadata service. The proxy checks at the moment of connecting, and writes down what was called. Stripe has published its own, [Smokescreen](https://github.com/stripe/smokescreen). In the model of [Chapter 1](./01-threat-models.md#what-does-one-control-change), this one filter made five ways longer or impossible.

**The network is stronger than the code here**, because it also applies to the PDF converter that isn't written in Go and that has never heard of your dialer.

## The metadata service

It's the most valuable target, and it can be protected separately. AWS's version 2 (IMDSv2) demands a token first, which is fetched with a `PUT` request and a special header. Most SSRF holes can only send a `GET` without headers of their own. In addition, the answer to the `PUT` has a hop limit of 1 by default, so a container behind a bridge doesn't get it.

Switch version 1 *off*. As long as both work, the protection isn't one. And give the role only what this service needs. At Capital One, that would have been the difference between an incident and a headline.

## If the answer isn't shown

"We only say whether it worked." That's called *blind* SSRF, and it's still useful for finding out what's there. Three targets, and what the customer sees:

| Target | Message | When |
|---|---|---|
| A port on which nobody listens | `connection refused` | at once |
| A web server | `200 OK` | at once |
| Something else that's running | `context deadline exceeded` | after the timeout |

With this, somebody can draw a map of your network, port by port. And a request can *do* something, even if nobody reads the answer: `http://10.0.0.5/admin/restart`.

So give the customer one message for everything ("couldn't be reached"), put the exact one into your own log, and don't do the work while they're waiting for it.

## What breaks this design?

- **The second HTTP client.** One team uses `Outside()`, the other `http.Get`. A linter rule helps: in this service, `http.DefaultClient` is forbidden.
- **The program that you start.** Browsers without a window, `convert`, `ffmpeg`, LibreOffice: all of them load addresses from their input. Only the network helps.
- **The queue.** The address is checked when it's *entered*, and called four weeks later. Check at the call.
- **An open connection.** Your transport keeps connections and uses them again. That's fine as long as the check applies to every *new* one, and `Outside()` isn't shared with calls to the inside.
- **Your own credentials.** The request to the customer's address contains your internal `Authorization` header or a trace header with customer numbers. Also at a redirect: Go removes `Authorization` when the domain changes, but not your own header `X-Internal-Key`.

## Experiment

```bash
cd projects/labs
go run ./19-security/ssrflab     # about 1 second
```

1. Add three addresses that you believe get past defense 6. (Ideas: `[fec0::1]`, `[::ffff:0:7f00:1]`, `http://127.0.0.1.nip.io`.) Which one surprises you?
2. Build the race: for defense 4, let the name change only at the *third* question. Does the defense hold? Why isn't that a repair?
3. Remove `Unmap()` from the complete check, and predict which row changes. Is it the one you thought?

## Exercises

1. **Review.** A service checks the address like this: `u.Hostname()` is on the list of allowed hosts, then `http.Get(u.String())`. The list contains `cdn.partner.example`. How does somebody get inside all the same?
2. **Design.** Link previews in a chat: 2,000 addresses per second, from everybody, to anywhere. Where does this service run, what can it reach, what does it send along, how large may an answer be, and what's kept?
3. **Decision.** A large customer wants webhooks to their *own* private network, through a VPN to yours. How do you allow this without opening the hole for all others?
4. **Incident.** In the log of the outgoing proxy, you find 400 requests to `10.0.0.0/8`, all refused, all from one customer. What do you do, and what do you look for in the days before?

## Common misconceptions

- **"We only allow https."** The inside also has TLS, and a redirect can lead to `http`.
- **"We check the address with a regular expression."** Which of the 15 does it know?
- **"Our network is separated anyway."** Then try it: `curl` from the container to the metadata service.
- **"It's only the test button."** It was only the test button.

## Interview perspective

If a design contains "the customer enters a URL", say so before you're asked. A good answer has three parts: check *at the connection*, not at the text (with rebinding as the reason); a place in the network from which there's nothing to get; and few rights for the role. Bonus point: that error messages and response times are also an answer.

## Solution to the prediction

(a) **9** of 15. (b) **4**: `0.0.0.0`, the other cloud's metadata service, NAT64, and the name that changes. (c) At the moment of connecting, with the address that's really used, or with a list of allowed targets.

## Summary

Whoever may give your service an address borrows its place in the network. Checks on the text fail because of notations, and checks before the request fail because of redirects and names that change. Check in the dialer, right before connecting, against everything that isn't public, or allow only a list. Better still, let the network do it, with a proxy for outgoing requests. Protect the metadata service separately, and give one message for all errors.

## Further reading

- [OWASP SSRF Prevention Cheat Sheet](https://cheatsheetseries.owasp.org/cheatsheets/Server_Side_Request_Forgery_Prevention_Cheat_Sheet.html) (type: guide). Separates the case with a list from the one without.
- [Preventing Server Side Request Forgery in Golang](https://www.agwa.name/blog/post/preventing_server_side_request_forgery_in_golang) — Andrew Ayer (type: article). Where the idea with `Dialer.Control` is explained in detail.
- [Use the Instance Metadata Service](https://docs.aws.amazon.com/AWSEC2/latest/UserGuide/configuring-instance-metadata-service.html) — AWS (type: documentation). Version 2, and how to switch off version 1.
