---
title: "The key was public, and it signed the login"
sidebar_label: Sessions and tokens
description: "Twelve tokens against four ways of checking them: code written by hand lets in 8 of 11 bad ones, a good library without options 5, a strict configuration 1. What sessions and tokens cost, what revoking costs, and why the strongest check doesn't help against a copied token."
---

# The key was public, and it signed the login

*This story is constructed. The numbers are measured below.*

A service checks JSON Web Tokens with a small function that somebody wrote in an afternoon. It reads the algorithm from the token's header, takes the key from the configuration, and compares. The login service signs with RS256, and its public key is on a page for everyone to see, as it should be.

Someone writes `"alg": "HS256"` into the header, and signs the token *with the text of the public key* as an HMAC secret. The function reads "HS256", takes the key from the configuration, calculates the HMAC, and compares. It fits. Now this person is customer number 1.

:::tip[Predict first]
Twelve tokens are given to a check: a good one, and eleven that must not get in. How many of the eleven get in with (a) a function written by hand, (b) the most widely used Go library, called without options, (c) the same library, configured strictly? And: what's faster to check, a session ID in a table in memory, or a signature with Ed25519? By what factor?
:::

## Two ways to remember who somebody is

After the login, HTTP has forgotten everything at the next request. There are two answers.

**A session.** The browser gets a long random number. The server keeps a table: number → who, since when, until when. The number itself means nothing.

**A token.** The browser gets a signed statement: "this is customer 7, until 15:04, for the shop service". The server keeps nothing. Whoever has the key can check it, everywhere, without asking anyone.

That's the whole difference: **a session is a question, and a token is an answer that was given earlier.** The answer can have become wrong in the meantime. Everything else in this chapter follows from this.

A JWT has three parts, separated by dots: a header (which algorithm, which key), the claims (who, for whom, until when), and a signature. The first two are only Base64, so *anybody can read them*. Don't put anything into them that the holder may not see.

## Twelve tokens, four checks

`tokenlab` makes twelve tokens and gives them to four checks:

| Token | By hand | Library | Strict | + session |
|---|:-:|:-:|:-:|:-:|
| A good one | in | in | in | in |
| Other customer, old signature | · | · | · | · |
| `alg: none`, no signature | **IN** | · | · | · |
| HS256, signed with the public key | **IN** | · | · | · |
| Brings its own key in the header | **IN** | · | · | · |
| Signed with a retired key | · | · | · | · |
| Expired yesterday | · | · | · | · |
| Never expires | **IN** | **IN** | · | · |
| Made for the newsletter service | **IN** | **IN** | · | · |
| From the test system, same key | **IN** | **IN** | · | · |
| From the link in a confirmation mail | **IN** | **IN** | · | · |
| The customer has logged out | **IN** | **IN** | **IN** | · |
| **Wrongly let in, of 11** | **8** | **5** | **1** | **0** |

There are three groups, and each needs a different answer.

**1. The token decides how it's checked.** The first three mistakes have one cause: the code reads the algorithm or the key *from the thing it's about to check*. In RFC 8725, the rule is that each key must be used with exactly one algorithm, and that this has to be checked. `golang-jwt` in version 5 gets this right by its types: an RSA public key can't be used as an HMAC secret, and `none` only works with a special constant **[Implementation detail: golang-jwt v5.4.0]**.

**2. The signature is right, and the token isn't for you.** The next four are real tokens, honestly signed. They were made for the newsletter, for the test system, or for a link that confirms a mail address. A library can't know what you expect. You have to say it:

```go
// parser knows what this service expects. There's one per service.
var parser = jwt.NewParser(
	jwt.WithValidMethods([]string{"EdDSA"}), // we choose, not the token
	jwt.WithIssuer("https://login.shop.example"),
	jwt.WithAudience("shop"),                // made for us
	jwt.WithExpirationRequired(),            // "never" isn't a date
)

func check(raw string) (*Claims, error) {
	var c Claims
	t, err := parser.ParseWithClaims(raw, &c, keyByID)
	if err != nil {
		return nil, err
	}
	if t.Header["typ"] != "at+jwt" { // access token, no mail link
		return nil, errors.New("wrong kind of token")
	}
	return &c, nil
}
```

`keyByID` looks up the `kid` of the header in *your own* list of keys. The header may choose from your keys. It may not bring one.

**3. Everything was right, and it isn't any more.** The customer has logged out, was blocked, has a new password. The signature doesn't know that. No configuration helps here, only a question to somebody who knows.

## What does a check cost?

| | Sign | Check | Bytes |
|---|---:|---:|---:|
| HS256 | 2.9 µs | 5.8 µs | 265 |
| EdDSA (Ed25519) | 23 µs | 50 µs | 308 |
| ES256 | 30 µs | 65 µs | 308 |
| RS256, 2048 bits | 0.84 ms | 31 µs | 564 |
| Session ID | | 0.11 µs | 26 |

(One processor, on battery, warmed up. The complete check of the token with all claims, not only the signature.)

The table in memory is 450 times as fast as Ed25519. That's not an argument for anything, though: the table is usually in Redis, and then the check costs a round trip of half a millisecond ([Module 9](../09-caching/08-redis-and-memcached.md)). **Tokens don't save computing time. They save a dependency.** A service in another region can check a token while the login service is down.

Choose by this: HS256 if the one who signs and the one who checks are the same service. As soon as there are two, everyone who can check can also sign, and then you want a key pair: Ed25519, or ES256 where a certificate or an old library demands it.

## What does it cost to take a token back?

A token can't be taken back. You can only do three things: let it run out soon, keep a list of those that are no longer valid, or ask each time, which makes it a session.

For a million active users:

| A token lives | Stolen, it works | Renewals per second |
|---|---|---:|
| 30 days | up to 30 days | 0.4 |
| 24 h | up to 24 h | 12 |
| 1 h | up to 1 h | 278 |
| 15 min | up to 15 min | 1,111 |
| 5 min | up to 5 min | 3,333 |
| 1 min | up to 1 min | 16,667 |

The renewal goes to the login service, with a *refresh token* that's only sent there. This one is a session: it's in a table, and it can be deleted. **So the usual design has both: a session with the login service, and short answers for everybody else.**

A list of revoked tokens is smaller than its reputation, because an entry can go as soon as the token would have expired anyway. With 50,000 logouts a day and tokens of 24 hours, that's 50,000 entries, 1.2 MB. With 15 minutes, it's 521 entries, 12 KB. That's small enough to be sent to every service each few seconds.

**[Common practice]** Tokens of 5 to 15 minutes, a refresh token that changes with every use, and for the few dangerous actions (change the password, pay out money) a question to the login service, whatever the token says.

**And if there's only one application with one database?** Then take sessions. You're asking the database anyway, logging out works, and none of the eleven tokens exists.

## A copied token is a good token

In 2023, somebody got into the support system of Okta, a company whose product is logins. Customers had attached HAR files to their support cases: recordings of their browser, made at the support team's request. **These recordings contained session cookies.** According to [Okta's report](https://sec.okta.com/articles/harfiles/), files of 134 customers were seen, and with the cookies from them, the sessions of 5 customers were hijacked.

Every check in the table above would have said "in", because the sessions were real. Three things help against copies:

- **Fewer places to copy from.** In the browser, that's a cookie with `HttpOnly` (scripts can't read it), `Secure` (only over TLS) and `SameSite=Lax`. Not `localStorage`, from which every script on the page can read. Not in URLs, which end up in logs. And a filter for HAR files.
- **A short time, and a second look for what's dangerous.**
- **Binding.** The token contains the fingerprint of a key that the client has to use as well: with mTLS (RFC 8705) or a signature for each request (DPoP, RFC 9449). A copy without this key is worthless. Okta itself now binds administrators' sessions to their network.

### The browser sends cookies by itself

If a foreign page contains a form that points to your shop, the browser sends the shop's cookie along. That's CSRF. `SameSite=Lax` stops most of it, but not a request from another subdomain of yours, which counts as the same *site*.

Since Go 1.25, the standard library has a protection that needs no hidden form fields: [`http.CrossOriginProtection`](https://pkg.go.dev/net/http#CrossOriginProtection). It looks at the `Sec-Fetch-Site` header, which browsers add and which scripts can't forge, and refuses changing requests from other origins.

```go
// Requests without the header (curl, other services) get through:
// they don't send a browser's cookies either.
srv := &http.Server{Handler: http.NewCrossOriginProtection().Handler(mux)}
```

It only covers methods that change something. If your `GET /logout` or `GET /delete` changes things, it's still open.

## What breaks this design?

- **The key changes, and everybody is logged out.** Publish the new key *before* you sign with it, and keep the old one as long as the last token lives. In [Chapter 6](./06-secrets.md), one wrong order costs 450,000 refused requests.
- **An unknown `kid` triggers a request.** If every token with an invented `kid` makes you ask the login service for its keys, a stranger controls how often you ask. Limit it to once per minute.
- **The clocks disagree.** Allow a leeway of 30 to 60 seconds, not of an hour.
- **Rights in the token.** `"role": "admin"` stays true for as long as the token lives, even if the person was fired five minutes ago. Put *who* into the token, and ask your own data for *what they may do* ([Chapter 5](./05-authorization.md)).
- **Session fixation.** Give out a new session ID at the moment of the login. Otherwise somebody can put a known ID into the victim's browser beforehand, and wait.

## Experiment

```bash
cd projects/labs
go run ./19-security/tokenlab     # about 3 seconds
```

1. Remove the four options from the strict check, one at a time, and predict which row changes. Is there one that nothing depends on?
2. Add a token whose `exp` is 40 years in the future. Which check notices it? Which claim would you use to limit the age, and who has to set it?
3. The confirmation mail has a key of its own instead of a `typ` of its own. Which rows does that close? What does it cost to run?

## Exercises

1. **Calculation.** 4 million active users, tokens of 10 minutes. How many renewals per second? The login service can do 2,000. What are your three options, and which one do you take?
2. **Debugging.** A service checks tokens with ten instances. After a key change, about 1 of 10 requests is refused, for 20 minutes. What happened? What do you look at first?
3. **Decision.** A mobile bank wants customers to be able to log out a stolen phone *immediately*. Design it: what's in the token, what's asked, when, and what happens if the login service is down?
4. **Review.** A colleague puts mail address, name and birthday into the token, "so that we save a query". Give two reasons against it that have nothing to do with speed.

## Common misconceptions

- **"JWTs are encrypted."** They're signed. Paste one into a decoder, and read it.
- **"The library checks everything."** It checks what you tell it. Without options, 5 of 11 get in.
- **"Tokens are more modern than sessions."** They solve a different problem: many services that shouldn't all ask one. If you don't have this problem, you only have the disadvantages.
- **"We delete the token at logout."** You delete *one copy*.

## Interview perspective

"Sessions or JWT?" is a trap for people who have a favorite. Start with the difference: a question versus an answer given earlier. Then ask how many services check, and how fast a logout has to work. A good sentence to end with: "short access tokens, a refresh token as a session in a table, and for payments we ask." If they ask for pitfalls, name the *cause* (the token decides how it's checked; nobody asks for whom it was made) rather than the list.

## Solution to the prediction

(a) **8**, (b) **5**, (c) **1**: the customer who has logged out. The session ID is about 450 times as fast to check as an Ed25519 token (0.11 µs against 50 µs), as long as the table is in your own memory.

## Summary

A session is a question, and a token is an answer from earlier. The one who checks decides about algorithm, key, issuer, audience, kind and expiry, never the token. Even a perfect check lets in whoever has logged out or whose token was copied. So let tokens live for minutes, keep the refresh token in a table, ask again before dangerous actions, and take plain sessions if there's only one application.

## Further reading

- [RFC 8725: JSON Web Token Best Current Practices](https://www.rfc-editor.org/rfc/rfc8725) (type: standard, 13 pages). Section 2 is a list of attacks, section 3 the answers.
- [Unauthorized Access to Okta's Support Case Management System: Root Cause and Remediation](https://sec.okta.com/articles/harfiles/) (type: incident report). Also read how long the logs led them in the wrong direction. [Chapter 13](./13-when-it-happens.md) comes back to it.
- [golang-jwt: Security considerations and parser options](https://golang-jwt.github.io/jwt/) (type: documentation).
