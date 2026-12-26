---
title: "Log in with a quiz, and the quiz logs in as you"
sidebar_label: OAuth and OIDC
description: "OAuth gives an app a right, and OpenID Connect tells it who somebody is. Nine attacks on a login with a small OAuth server, each defense alone and all but one: which parameter stops what, and why an app without a secret can't afford to forget any of them."
---

# Log in with a quiz, and the quiz logs in as you

*This story is constructed. The attacks are carried out below.*

An app has a button "Log in with BigMail". After the login, it gets an access token from BigMail, asks BigMail "whose token is this?", gets "ann@bigmail.example", and logs in Ann. It works perfectly.

Ann also plays a quiz that has the same button. The quiz gets an access token for Ann, too, and it's a perfectly good one. Its owner sends this token to the first app. The app asks BigMail "whose token is this?", gets "ann@bigmail.example", and logs in: the owner of the quiz, as Ann.

Nobody has broken anything. The app has asked the wrong question. "Whose token is this?" isn't the same as "who's sitting in front of me?"

:::tip[Predict first]
An app on a server has a secret and nine more defenses: `state`, PKCE, `nonce`, exact redirect URIs, codes that work once, a check of `aud`, one of `iss`, the pair of issuer and `sub` as a key, and refresh tokens that change. You remove one of the nine. For how many of them does an attack work now? And for an app on a phone, which has no secret?
:::

## Two questions that look alike

**OAuth 2.0** answers: *may this app do something in my name?* Ann allows a print shop to read her photos. The print shop gets an **access token**, a key for the photo service. What the token looks like is none of the print shop's business.

**OpenID Connect** (OIDC) is a layer above it and answers: *who has just logged in?* The app gets an **ID token**, a signed statement made for *this* app: who (`sub`), from whom (`iss`), for whom (`aud`), when.

| | Access token | ID token |
|---|---|---|
| Says | "whoever holds this may read photos" | "Ann has logged in to app X, just now" |
| Made for | the API | the app |
| `aud` is | the API | the app |
| The app | passes it on, doesn't look inside | checks it, and never passes it on |

The app in the story used an access token as proof of who's there. With an ID token, it would have seen that `aud` is the quiz.

## The way of a login

There's one flow that you need for people: the *authorization code flow* with PKCE. The older ones (implicit, password) are gone: RFC 9700 says that the password grant must not be used, and advises against the implicit one.

```mermaid
sequenceDiagram
    participant B as Browser
    participant A as App
    participant L as Login service
    B->>A: "Log in"
    A->>A: makes state, nonce, verifier
    A->>B: go to L, with state, nonce, hash of the verifier
    B->>L: Ann logs in there
    L->>B: back to the app, with code and state
    B->>A: code, state
    A->>A: is this the state that I gave this browser?
    A->>L: code + verifier (+ secret)
    L->>A: ID token, access token, refresh token
    A->>A: checks signature, iss, aud, exp, nonce
```

There are two channels, and that's the point. What goes *through the browser* can be seen, copied and exchanged: it's in the history, in logs, in the `Referer`. What goes *directly* from the app to the login service can't. So only a code goes through the browser, which is worthless on its own, lives for a minute, and works once.

Now the parameters make sense. Each one ties two things together that an attacker would like to separate:

| Parameter | Ties | To |
|---|---|---|
| `state` | the answer | the browser that has started |
| PKCE (`verifier`) | the exchange of the code | whoever has started |
| `nonce` | the ID token | this login |
| redirect URI, exact | the code | the right app |
| client secret | the exchange | the app's server |
| `aud` | the token | the app it was made for |
| `iss` | the answer | the login service that was asked |

PKCE ("pixy") is the simplest of them: the app makes up a random number, sends its SHA-256 through the browser, and the number itself directly. Whoever steals the code doesn't have the number.

## Nine attacks, one defense at a time

`oauthlab` contains a small login service, an app, and an attacker with nine attacks. First, only one defense is switched on at a time. What stops what?

| Attack | Stopped by any one of |
|---|---|
| The victim gets the attacker's login (and stores their card there) | `state`, PKCE, `nonce` |
| A stolen code, exchanged directly | secret, PKCE |
| A stolen code, put into the attacker's own login | PKCE, `nonce` |
| The code is sent to `shop.example.evil.net` | secret, exact URI |
| The same code twice | code works once |
| A token that was made for a quiz app | `aud` |
| A second login service that lies | `iss` |
| The same mail address at another service | `iss` + `sub` as the key |
| A stolen refresh token, a month later | rotation |

No defense stops more than three attacks, and five of the nine are stopped by exactly one. **There's no strongest parameter.** But they overlap, and that's visible in the other direction, with everything on but one:

| Missing | App with a secret | App without a secret |
|---|---|---|
| `state` | – | – |
| PKCE | – | **stolen code** |
| `nonce` | – | – |
| Exact URI | – | **code to `evil.net`** |
| Code works once | same code twice | same code twice |
| `aud` | quiz app | quiz app |
| `iss` | – | **the lying service** |
| `iss` + `sub` | same mail address | same mail address |
| Rotation | stolen refresh token | stolen refresh token |

On a server, the secret covers for three mistakes. On a phone or in a browser, there *is* no secret, because everybody can take the app apart and read it. Then each of these three opens a hole at once. That's why RFC 9700 says that public clients must use PKCE, that redirect URIs must be compared exactly, and that refresh tokens of public clients must be bound to the client or change with every use.

Three of the attacks deserve a second look.

**The victim gets the attacker's login.** This sounds harmless: why would anybody give away their own account? Because the victim then works in it. They upload a passport, or enter a credit card, and the attacker reads along later.

**A second login service that lies.** The app offers several logins, and one of them is under the attacker's control. The victim chooses it, but it forwards them to the *honest* service. The code from the honest one comes back to the app, and the app sends it, with the verifier, to where it thinks it belongs: to the attacker. RFC 9207 solves this with an `iss` parameter in the answer.

**The same mail address at another service.** The app uses the mail address as the key for its users. At another login service, anybody can register with any address, which nobody checks. The key has to be the pair `iss` and `sub`. An address is contact data. It changes, and it's given to somebody else.

## Which flow for whom?

| Who | Flow | Keep in mind |
|---|---|---|
| Web app with a server | code + PKCE + secret | tokens stay on the server, the browser gets a session cookie |
| App in the browser only | code + PKCE, better: a small server for it | whatever a script can read, a foreign script can read |
| Phone app | code + PKCE, in the *system's browser* | not in a window of the app: it could read the password |
| TV, command line | device code | the user types a short code elsewhere; phishing is easy here |
| Service without a human | client credentials, better: the identity of the platform | [Chapter 4](./04-service-identity.md) |

For your own web app, the first row is nearly always right, and the browser never sees a token. This pattern is called *backend for frontend*.

In Go, take `golang.org/x/oauth2` for the flow, which has PKCE built in, and `github.com/coreos/go-oidc` for the ID token:

```go
verifier := oauth2.GenerateVerifier() // goes into the session
url := cfg.AuthCodeURL(state, oidc.Nonce(nonce),
	oauth2.S256ChallengeOption(verifier))

// … later, when the browser comes back:
if r.FormValue("state") != session.State { /* refuse */ }
tok, err := cfg.Exchange(ctx, r.FormValue("code"),
	oauth2.VerifierOption(session.Verifier))
// …
raw, _ := tok.Extra("id_token").(string)
id, err := idVerifier.Verify(ctx, raw) // signature, iss, aud, exp
// …
if id.Nonce != session.Nonce { /* refuse */ } // the library doesn't
user := users.Find(id.Issuer, id.Subject)   // not by mail address
```

The comments mark what the libraries leave to you.

## Refresh tokens that change

A refresh token lives for months. If it's stolen, nobody notices, unless it changes with each use:

1. The app uses R1 and gets R2. R1 is now used up.
2. The thief uses R1. It has already been used: **somebody has a copy.**
3. The login service doesn't know which of the two is the thief. So it deletes the whole family, and both have to log in again.

That's an alarm, not only a protection. It has a known problem: the answer with R2 is lost on the way, the honest app tries again with R1, and is thrown out. Most services therefore accept the old one for a few seconds more. That's a trade-off that you make on purpose, not an error.

## What breaks this design?

- **Redirect URIs with a wildcard.** `https://*.shop.example` is one forgotten subdomain away from giving the codes away. The attack with `shop.example.evil.net` works against comparisons by prefix.
- **`aud` isn't checked in the API.** The mirror image of the story: your API accepts any token from your login service, including those that were made for the newsletter ([Chapter 2](./02-sessions-and-tokens.md#twelve-tokens-four-checks)).
- **Scopes as rights.** `invoices:read` says what the *app* may do in Ann's name. Whether Ann may see invoice 48214 is a different question ([Chapter 5](./05-authorization.md)).
- **Logging out.** The app deletes its session, and the login service's session goes on. One click on "Log in", and the next person at this computer is Ann.
- **The login service is down.** Nobody new can log in, and sessions that exist go on if you've made them independent. That's a decision about availability ([Module 17](../17-reliability/03-failure-domains.md)).

## Experiment

```bash
cd projects/labs
go run ./19-security/oauthlab     # one second
```

1. Switch off *two* defenses for the app with a secret. Predict which pairs open a new hole before you change the code. How many of the 36 pairs do you expect?
2. The lab's app compares redirect URIs exactly. Replace this by `strings.HasPrefix`, and find an address that gets through although it ends in `.example`.
3. Write a tenth attack: the login service's answer contains the ID token, and somebody exchanges only the access token. Which claim of the ID token (`at_hash`) helps?

## Exercises

1. **Explain it.** A colleague asks: "We have PKCE. Why do we need `state`?" Answer with the first table. Then name the one thing that `state` is also used for in practice.
2. **Debugging.** After a deploy, 2% of the logins fail with "wrong state". The app has two instances, and `state` is kept in memory. Explain the 2% (it isn't 50%). What are two ways to repair it?
3. **Design.** Your company buys another one with its own login service. For a year, both have to work, and some people have accounts in both. What's the key of your user table, and how do you join two accounts *without* using the mail address as proof?
4. **Decision.** A partner wants "a token that doesn't expire" for a nightly job. What do you offer instead?

## Common misconceptions

- **"OAuth is for logging in."** OAuth is for permissions. OIDC is for logging in.
- **"PKCE is only for phones."** It protects everybody who receives a code, and stops one more attack than the secret does. RFC 9700 recommends it for apps with a secret as well.
- **"We built the login ourselves, it was quicker."** It was, until the first of the nine.
- **"The mail address is unique."** At *one* provider, today.

## Interview perspective

If you're asked to "explain OAuth", don't recite the arrows. Say why there are two channels, and that everything through the browser counts as public. Then derive the parameters: "each one ties two things together". Candidates who can say what PKCE does that a client secret can't are rare. (It stops a stolen code from being put into the attacker's *own* login at the same app: the app's server would happily add its secret.)

## Solution to the prediction

For the app on a server, **4** of the 9 open a hole when they're missing: code once, `aud`, `iss` + `sub`, rotation. For the app without a secret, it's **7**: PKCE, the exact URI and `iss` as well. Without `state` or `nonce`, nothing works in either case, because PKCE covers them.

## Summary

An access token says what somebody may do, and an ID token says who has logged in, to which app. Whatever goes through the browser is public, so each parameter of the flow ties two things together that mustn't be separated. The defenses overlap on a server and hardly at all on a phone. Use the code flow with PKCE, compare redirect URIs exactly, check `iss`, `aud` and `nonce`, take `iss` + `sub` as the key, and don't build it yourself.

## Further reading

- [RFC 9700: Best Current Practice for OAuth 2.0 Security](https://www.rfc-editor.org/rfc/rfc9700) (type: standard). Section 2 is a list you can go through with your own app; section 4 explains each attack.
- [RFC 7636: Proof Key for Code Exchange](https://www.rfc-editor.org/rfc/rfc7636) (type: standard, short).
- [OpenID Connect Core, section 3.1.3.7](https://openid.net/specs/openid-connect-core-1_0.html#IDTokenValidation) (type: standard). The list of checks for an ID token.
