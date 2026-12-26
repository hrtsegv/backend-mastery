---
title: "The signature was genuine, and the payment came twice"
sidebar_label: Replay and abuse
description: "Six ways to sign a message against seven attacks: a correct signature alone stops two of them. What a request of 200 KB can cost a server, with and without a limit. And what limits do against a list of a million leaked passwords: nothing, if the attacker has 20,000 addresses."
---

# The signature was genuine, and the payment came twice

*This story is constructed. The numbers are measured or calculated below.*

The payment provider sends a message for each payment: "paid 100 for order 7". It's signed with HMAC, and the signature is checked, with `hmac.Equal`. The security review was very content with this.

One of these messages ends up in a log, together with its signature. Somebody sends it again. The signature is still correct, because nothing has been changed. The shop credits the 100 a second time, and then a third.

**A signature says who wrote something. It doesn't say when, how often, or to whom.**

:::tip[Predict first]
(a) Of seven attacks on a webhook (forged, changed, repeated after a day, repeated after ten seconds, …), how many does a correct signature over the body stop? (b) Somebody sends you 200 KB of gzip data. How much memory can that cost? (c) A million leaked names and passwords are tried on your service, and 0.2% of them work. You allow 20 attempts per IP address and hour. How many accounts are lost in a day if the attacker has 1, 100 or 20,000 addresses?
:::

## Six ways to sign a message

`abuselab` sends an honest message, and then seven dishonest ones, to six receivers:

| | None | Body | + ID stored | Body, time | All, time | … and once |
|---|:-:|:-:|:-:|:-:|:-:|:-:|
| Written by somebody else | **IN** | · | · | · | · | · |
| Amount changed | **IN** | · | · | · | · | · |
| Repeated, a day later | **IN** | **IN** | · | · | · | · |
| … with a new time | **IN** | **IN** | · | · | · | · |
| … with a new ID | **IN** | **IN** | **IN** | · | · | · |
| Repeated after 10 seconds | **IN** | **IN** | · | **IN** | **IN** | · |
| From the test system to the real one | **IN** | **IN** | **IN** | **IN** | · | · |

Each column repairs something, and only the last one repairs everything:

**What isn't signed can be changed.** In the third column, the receiver remembers the ID of each message. But the ID is in a header, and isn't part of the signature. So the attacker takes a new one. *Everything that you make a decision on* belongs under the signature: the time, the ID, the path, the receiver.

**A time window limits, and doesn't prevent.** Five minutes are common, because clocks differ and deliveries are late. Within five minutes, a message can be repeated a hundred times.

**So remember the ID as well.** But not forever: only as long as the time window. Older messages are refused by their time already. Without the window, the list would have to grow forever, and without the list, the window would be a hole. **The two only work together.**

The receiver, complete:

```go
// The signature covers all that we decide on.
text := fmt.Sprintf("%s.%s.%d.%s", r.URL.Path, id, sent, body)
if !hmac.Equal(sig, mac(key, text)) {
	return errSignature
}
if age := now.Sub(time.Unix(sent, 0)); age.Abs() > 5*time.Minute {
	return errOld
}
// The ID and the effect are stored in one transaction. If the ID is
// there already, then it's a repetition: answer 200, do nothing.
return store.Once(ctx, id, func(tx pgx.Tx) error { /* … */ })
```

You already know the last step from [Module 11](../11-distributed-foundations/05-delivery-semantics.md): the sender *itself* repeats messages if your answer is lost. An honest and a dishonest repetition look alike, and the same protection is good for both.

One more point: which key? Accept two at a time, or you'll never be able to change it ([Chapter 6](./06-secrets.md#changing-a-key-is-a-question-of-order)).

### Idempotency keys belong to somebody

An idempotency key works the other way round: the *client* sends it, and gets the stored answer for a repetition. If you look up the answer only by this key, then somebody who guesses or finds a foreign key gets the foreign *answer*, with everything in it. The key in your table has to be `(customer, key)`. And also store a hash of the request: the same key with a different content is an error, not a repetition.

## Small requests, big work

An attack that takes your service down doesn't need a botnet. It needs a request that's cheap for the sender and expensive for you:

| Request | Sent | CPU | Allocated |
|---|---:|---:|---:|
| An order as JSON | 62 B | 2.7 µs | 1.4 KB |
| A login (Argon2id, 19 MiB) | 17 B | 25.7 ms | 19.9 MB |
| 1 MB of `[],[],[]` as JSON | 1.1 MB | 67.5 ms | 36.8 MB |
| 200 MiB of zeros, packed with gzip | 204 KB | 515 ms | **541 MB** |
| … at most 1 MiB is unpacked | 204 KB | 1.4 ms | 2.3 MB |
| A white picture, 12,000 × 12,000 | 18 KB | 458 ms | 144 MB |
| … its size is looked at first | 18 KB | 5 µs | 6 KB |

(One processor, on battery, warmed up.)

A login costs 9,500 times as much as an order. With all 16 threads, this computer manages 622 logins per second. So somebody who sends 622 wrong passwords per second, 10 KB/s, stops *everything*. And the picture has 18 KB, and with four color channels per pixel it would be 576 MB.

The rule for this: **limit what comes out, not what goes in.** `MaxBytesReader` limits the 204 KB. The harm is in the 200 MiB behind them:

```go
z, err := gzip.NewReader(http.MaxBytesReader(w, r.Body, 1<<20))
// …
out, err := io.ReadAll(io.LimitReader(z, max+1))
if len(out) > max { /* 413 */ }

c, _, err := image.DecodeConfig(f) // only the header
if err != nil || c.Width*c.Height > 20_000_000 { /* 400 */ }
```

And for expensive work, a limit on **how many at the same time**, not only how many per second. Eight password hashes at once, the ninth waits briefly, and the hundredth gets 503. That's a bulkhead, as in [Module 17](../17-reliability/05-breakers-and-bulkheads.md), only against a different cause.

Go through your endpoints with one question: *which one costs the most per byte?* Search with a leading wildcard, `?limit=1000000`, reports over ten years, GraphQL with five levels, a regular expression from the user. (Go's `regexp` runs in linear time **[Guaranteed]**. Many other languages' doesn't.)

### When the protocol itself is the lever

In 2023, *Rapid Reset* used a property of HTTP/2: a client may open a stream and cancel it at once. A canceled one no longer counts toward the limit of parallel streams, but the server has already begun to work. With 20,000 machines, Cloudflare saw 201 million requests per second, nearly three times the previous record.

The error wasn't in the code of a single program. There was a limit, and it counted the wrong thing: *open* streams, not *started* ones. Take that along for your own limits: **what does it count, and can somebody make it count nothing?**

## A list of leaked passwords

People use the same password in several places. So somebody takes a list from a foreign leak and tries it on you. That's *credential stuffing*. There's nothing to guess: one attempt per account. A million pairs, 0.2% of them work with you, too **[Approximation]**. After a day, these accounts are lost:

| Protection | 1 address | 100 | 20,000 | Who else is hit? |
|---|---:|---:|---:|---|
| None | 2,000 | 2,000 | 2,000 | |
| 5 attempts per name and hour | 2,000 | 2,000 | 2,000 | |
| 20 per address and hour | 1 | 96 | **2,000** | an office with 200 people |
| Both | 1 | 96 | 2,000 | the same |
| Both, and 200,000 per day in total | 1 | 96 | 300 | **everybody**, once it's reached |
| Leaked passwords are refused (90%) | 200 | 200 | 200 | whoever uses one |
| Second factor for 60% of the accounts | 800 | 800 | 800 | |

**The limit per name does nothing**, because each name is tried only once. It's against a different attack, guessing on *one* account. The limit per address helps against beginners. Addresses can be rented, by the ten thousand, from real households.

What helps is making the password worth nothing: refuse passwords that are on known lists (at registration and at login; the list of *Have I Been Pwned* can be queried without sending it the password), a second factor, passkeys.

And a limit that *blocks accounts* is itself a weapon: whoever types a wrong password for you five times locks you out. Slow down rather than lock, and leave known devices alone.

How a limit works across many instances is in [Module 10](../10-scalability/09-rate-limiting-at-scale.md). Here it's about something else: **a limit is only as good as the property that it counts by.** The best one is what's expensive for the attacker to replace. An IP address costs a fraction of a cent. An account with a verified phone number costs more, and one that has paid costs the most.

## Abuse that isn't an attack

Someone registers 5,000 accounts for the free trial. Someone uses your invitation mail to send advertising, with the text in the field "name". Someone calls your "send code by SMS" with expensive numbers abroad, and shares the income with the operator there.

No access was broken, no input was malicious. Everything worked as intended. You find such things with a question for each new feature: **what does it cost us, who benefits, and what happens if somebody does it 10,000 times?** Then set a limit from the start: SMS per number, per account, per country, and in euros per day in total.

## What breaks this design?

- **The limit fails.** Redis is down. Let everything through, or nothing? For reading: through. For login and SMS: a coarse limit in the instance's own memory.
- **The limit is behind the work.** First the password was calculated, then the counter was looked at.
- **The address comes from a header** that the client writes itself ([Chapter 10](./10-two-parsers.md#whose-address-is-this)).
- **The honest one is thrown out.** Behind one address there can be an office, a university or a mobile operator. Look at who's blocked before you switch it on: count for a week first, without blocking.
- **The answer gives something away.** "Wrong password" and "unknown user" are two answers. So is a login that takes 1 ms for unknown names and 26 ms for known ones. Always calculate the hash.

## Experiment

```bash
cd projects/labs
go run ./19-security/abuselab     # about 5 seconds
```

1. Add a sixth message field: the currency, which isn't signed. Which attack does it make possible? What do you do so that a *new* field can't be forgotten?
2. Pack the 200 MiB twice: gzip in gzip. How small does it get, and what does your limit do?
3. How many addresses does the attacker need so that a limit of 5 per hour and address no longer matters? Check the formula in the third section.

## Exercises

1. **Calculation.** Time window 5 minutes, 800 webhooks per second, an ID of 32 bytes plus 40 bytes for administration. How large does the list of seen IDs get? What would it be without a time window, after a year?
2. **Design.** "Forgot password" sends a mail. Name three ways to abuse this, and a limit for each: what does it count by?
3. **Review.** An API gives out download links: `/dl/{file}?expires=…&sig=…`, with `sig = HMAC(file + expires)`. Find two problems. (One is in the `+`.)
4. **Decision.** During an attack, you can block a whole country in which you have 2% of your customers. What do you need to know to decide? Who decides?

## Common misconceptions

- **"It's signed, so it's safe."** Against forging and changing. Five of the seven attacks were left.
- **"HTTPS prevents repeating."** It prevents repeating *on the line*. It doesn't help with what was in a log.
- **"We have a rate limit."** By what, where, and before or after the expensive part?
- **"Nobody would do that, there's nothing in it for them."** An SMS abroad brings money.

## Interview perspective

"Design a webhook system" is a common question, and most people stop at the signature. Go on: time and ID under the signature, a window, an ID remembered for the same time, stored together with the effect, two keys at once. If you're asked for a rate limiter, ask *against what* first. The answer for "protects our database" is different from the one for "protects accounts", and that's exactly what the question is about.

## Solution to the prediction

(a) **Two** of seven. (b) **541 MB** allocated, with 200 MiB of result. (c) **1**, **96** and **2,000**: with enough addresses, the limit does nothing.

## Summary

A signature protects only what's under it, and not against repeating. Sign everything you decide on, limit the time, remember the ID for the same time, and store it together with the effect. Limit what comes *out* of a request, and how much expensive work runs at once. Choose for each limit what it counts by, so that a replacement is expensive. And ask of each feature what happens if somebody does it 10,000 times.

## Further reading

- [Standard Webhooks: specification](https://github.com/standard-webhooks/standard-webhooks/blob/main/spec/standard-webhooks.md) (type: specification). What a good signature contains, with reasons.
- [HTTP/2 Zero-Day Vulnerability Results in Record-Breaking DDoS Attacks](https://blog.cloudflare.com/zero-day-rapid-reset-http2-record-breaking-ddos-attack/) — Cloudflare (type: incident report).
- [OWASP Credential Stuffing Prevention Cheat Sheet](https://cheatsheetseries.owasp.org/cheatsheets/Credential_Stuffing_Prevention_Cheat_Sheet.html) (type: guide).
