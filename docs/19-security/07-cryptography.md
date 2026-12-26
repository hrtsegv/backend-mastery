---
title: "It was encrypted, and the amount was changed anyway"
sidebar_label: Cryptography
description: "Good algorithms, used wrongly: an encrypted amount becomes 100 times as high without the key, a repeated nonce reveals a password, a home-made signature is extended, a token is guessed in 0.3 seconds. What each primitive promises, what a password hash costs, and the short list of what to take."
---

# It was encrypted, and the amount was changed anyway

*This story is constructed. The attacks are carried out below.*

A payment order travels through a queue that belongs to somebody else. So it's encrypted, with AES and a key of 256 bits. The security review is content: AES-256, very good.

Somebody at the operator of the queue can't read the order. But they know what it looks like, because they send orders themselves: `{"to":"DE07","cents":0000100}`. They change four bytes in the encrypted text. The receiver decrypts it, and reads `{"to":"DE07","cents":9999100}`.

The key is still secret. AES isn't broken. **Encryption promises that nobody can read it. It never promised that nobody can change it.**

:::tip[Predict first]
(a) A service signs URLs with `SHA-256(secret + message)`. Somebody knows a message and its signature, but not the secret. Can they sign a *longer* message? (b) A token for "forgot password" has 32 hexadecimal characters and comes from `math/rand`, seeded with the time in milliseconds. It was sent within the last minute. How long does it take to guess it? (c) How many passwords per second can your laptop try if they're stored as SHA-256 with a salt, and how many with bcrypt at cost 10?
:::

## What each one promises

Most mistakes in cryptography aren't in the mathematics. Somebody has taken the wrong tool. So here are the promises, and nothing else:

| Tool | Promises | Doesn't promise |
|---|---|---|
| **Hash** (SHA-256) | the same input gives the same short output; nobody finds a second input for it | who has calculated it. Everybody can |
| **MAC** (HMAC-SHA-256) | made by somebody who has the shared key | *which* of the two |
| **Signature** (Ed25519) | made by the holder of the private key; everybody can check | that it's new, or meant for you |
| **Encryption** (AES-CTR) | unreadable without the key | that it hasn't been changed |
| **AEAD** (AES-GCM, ChaCha20-Poly1305) | unreadable, *and* unchanged | that it's new, or in the right place |
| **Password hash** (Argon2id) | every guess is expensive | that the password is good |

If a colleague says "we hash it, so nobody can change it", you can see in the first two rows what's missing: a key.

## Encrypted isn't protected

`cryptolab` does what the story says:

```text
AES-CTR, 4 bytes changed on the way:  {"to":"DE07","cents":9999100}
AES-GCM, one bit changed on the way:  message authentication failed
AES-GCM, moved to another customer:   message authentication failed
```

AES in CTR mode makes a stream of random-looking bytes, and combines it with the text by XOR. Whoever flips a bit in the encrypted text flips the same bit in the plain one. If you know what was there, you can write what you want.

**AEAD** (*authenticated encryption with associated data*) does both at once. In Go:

```go
block, err := aes.NewCipher(key) // 32 bytes from crypto/rand
// …
box, err := cipher.NewGCMWithRandomNonce(block)
// …
sealed := box.Seal(nil, nil, card, []byte("customer 7"))
card, err = box.Open(nil, nil, sealed, []byte("customer 7"))
```

The last argument is the *associated data*. It isn't encrypted, and it isn't stored either. It's what must be the same when opening: whose data is it, which table, which column, which version? Without it, somebody with write access to the database can move an encrypted value from one customer to another, and it opens there perfectly. It costs nothing. Always fill it in.

## A number that may only be used once

AES-GCM needs a nonce of 12 bytes for each message. It isn't secret. It just mustn't ever come twice with the same key.

What happens if it does? A counter that starts at 0 again after every restart is enough. I send one message myself and know its text. Another one, with the same nonce, contains something secret. XOR of the two encrypted texts and my own text gives:

```text
"The new password for the database is: tr0ub4dor&3"
```

Nothing had to be guessed. And with the same trick, somebody can also get the key that protects against changes, and then forge messages.

**Random nonces are the simple answer**, and since Go 1.24 `cipher.NewGCMWithRandomNonce` does it for you. With 96 bits, how likely is it that one comes twice?

| Messages with one key | Probability |
|---:|---:|
| 1 billion | 6 · 10⁻¹² |
| 2³² (4.3 billion) | 10⁻¹⁰ |
| 10¹² | 6 · 10⁻⁶ |
| 10¹⁴ | 6 % |

NIST's limit is 2³² messages per key. That sounds like a lot. A service with 10,000 messages per second gets there in five days. With a data key per customer ([Chapter 6](./06-secrets.md#envelopes)), you never have to think about it again.

## Home-made signatures

`SHA-256(secret + message)` looks like a MAC. The lab knows a message, its signature and the length of the secret, and doesn't know the secret:

```text
known:   file=report.pdf&user=7       and its signature
new:     file=report.pdf&user=7 … &user=1
the server calculates the same signature: accepted
the same attack on HMAC-SHA-256: refused
```

The result of SHA-256 *is* its internal state at the end. Whoever has it can go on calculating where the server stopped. The `…` are the padding bytes that lie in between. HMAC hashes twice, with the key in both, and the state in between never becomes visible.

`hmac.New(sha256.New, key)` is one line. There's no reason for any other construction.

**And what do you sign?** Join the parts so that they can't be shifted. `"ab" + "c"` and `"a" + "bc"` are the same bytes. Separate them with a character that can't occur in them, or write the length in front of each. And sign the *bytes that arrive*, not those that you get after reading and writing again ([Chapter 10](./10-two-parsers.md)).

### Comparing takes time

Does `==` give away how many bytes were right? 32 bytes, in nanoseconds:

| The first … bytes are right | 0 | 8 | 16 | 24 | 31 |
|---|---:|---:|---:|---:|---:|
| Loop that stops at the first difference | 2.3 | 5.9 | 10.1 | 13.9 | 17.0 |
| `bytes.Equal` | 3.6 | 3.8 | 4.1 | 4.3 | 4.3 |
| `hmac.Equal` | 10.8 | 10.8 | 10.8 | 10.8 | 10.8 |

Yes, measurably, and with `bytes.Equal` as well, by 0.7 nanoseconds. Over a network, that can hardly be seen under the noise. In 2020, researchers showed ways to get around part of the noise, by sending two requests in one packet and looking only at the *order* of the answers. So take `hmac.Equal` or `subtle.ConstantTimeCompare`. They cost 10 nanoseconds and end the discussion. But if this is number one on your list, then the list is wrong.

## Chance that isn't one

```go
r := rand.New(rand.NewSource(time.Now().UnixMilli())) // math/rand
```

A token from this has 32 characters and looks perfect. The lab knows that it was sent within the last minute, tries every millisecond, and has it after 37,001 attempts, in **0.3 seconds**.

A token is only as random as what it was made from. Here that's one of 60,000 milliseconds, 16 bits. Whoever has a single token from the ordinary `math/rand` can calculate the next ones as well.

`crypto/rand` for everything somebody mustn't guess. Since Go 1.24, there's `rand.Text()`: 26 characters, 130 bits, usable in URLs. `crypto/rand.Read` never returns an error any more: if the operating system has no random numbers, the program stops **[Guaranteed since Go 1.24]**.

## Passwords

A password hash protects *after* the table has been stolen. From then on, the thief guesses at home, without your rate limit. The only thing that you can still determine is what a guess costs. On this laptop, with all 16 threads, against a list of a billion leaked passwords:

| Method | One login | Guesses/s | List done after |
|---|---:|---:|---:|
| SHA-256 with salt | 0.0001 ms | 38.7 million | **26 seconds** |
| PBKDF2-SHA-256, 600,000 | 84 ms | 97 | 119 days |
| bcrypt, cost 10 | 47 ms | 249 | 46 days |
| bcrypt, cost 12 | 188 ms | 55 | 212 days |
| Argon2id, 19 MiB, t=2, p=1 | 21 ms | 104 | 112 days |
| Argon2id, 64 MiB, t=3, p=4 | 42 ms | 27 | 435 days |

(On battery, warmed up. Per account: with a salt, every account has to be attacked separately.)

A thief has no laptop, but graphics cards, and there the order changes. SHA-256 and PBKDF2 need hardly any memory, so thousands of guesses run side by side. **Argon2id needs 19 MiB per guess, and memory is what a graphics card doesn't have enough of.** That's visible in the table already: with 16 threads, Argon2id with 19 MiB takes less time per login than bcrypt at cost 10, and still allows fewer guesses. All cores share the same memory.

**[Common practice]** Argon2id with at least 19 MiB, t=2, p=1 (OWASP). bcrypt is fine if you already have it, with one trap: **it only looks at 72 bytes.** Go's package refuses longer ones with an error. Others cut them off silently.

There's another side to it: a login costs *you* 21 ms and 19 MiB as well. 1,000 logins at once are 19 GB. Limit how many are calculated at the same time ([Chapter 11](./11-replay-and-abuse.md#small-requests-big-work)).

And the rules for the passwords themselves have changed. NIST (SP 800-63B-4) demands: at least 15 characters if the password is the only factor, **no** rules about special characters, **no** regular change, and a comparison with lists of leaked passwords. The best password is none at all: passkeys can't be guessed, and can't be typed into a wrong page.

## The short list

| You need | Take | Not |
|---|---|---|
| Encrypt data | `cipher.NewGCMWithRandomNonce`, with associated data | CTR or CBC alone |
| Encrypt files or streams | `filippo.io/age` | your own format |
| A signature, one key on both sides | `crypto/hmac` with SHA-256 | `sha256(key + text)` |
| A signature that others check | `crypto/ed25519` | RSA with your own padding |
| Random | `crypto/rand` | `math/rand` |
| Passwords | `argon2.IDKey` | any fast hash |
| Several keys from one | `crypto/hkdf` | the same key for two purposes |
| Between two computers | TLS 1.3, `tls.Config` nearly empty | your own protocol |

**Why don't you build it yourself?** Not because you're too stupid. Because it *works* if it's wrong. A bad sort function gives wrong results. Bad encryption gives unreadable text that can be decrypted again, and all tests are green. The four mistakes in this chapter are all of this kind.

### What about quantum computers?

They'd break RSA and elliptic curves, not AES-256, SHA-256 and HMAC. Whoever records your traffic today could read it in 15 years. Go does the important part on its own: TLS connections use the hybrid key exchange X25519MLKEM768 by default since 1.24, if the other side can. Your task is a list: where do we use which algorithm? And a version number in everything that you store, so that you can change it.

## What breaks this design?

- **The same key for two things.** Encrypting and signing, test and production, cookies and URLs. A message from one can be used in the other. Derive separate ones with HKDF and a name for the purpose.
- **An error message that distinguishes.** "Wrong padding" and "wrong signature" as two different answers have been enough to decrypt whole messages. One answer for everything.
- **An old value is a valid value.** AEAD doesn't notice when somebody puts back last week's encrypted balance. That needs a version in the associated data, and somebody who knows the current one.
- **Compressing before encrypting.** The length gives away how well something could be compressed, and so whether two parts were the same. This was the attack CRIME.
- **No version.** Without a field "made with method 2, key 14", you can never change the method.

## Experiment

```bash
cd projects/labs
go run ./19-security/cryptolab     # about 12 seconds
```

1. In section 1, put the length of the message into the associated data. Which attack becomes harder by that? (Think first. The answer is unpleasant.)
2. Change `cost` in bcrypt from 10 to 14, and predict both columns.
3. Seed the generator in section 6 with nanoseconds instead of milliseconds. How long does the search take now, if the attacker knows the second? Is that enough?

## Exercises

1. **Review.** `token = base64(userID + ":" + expiry + ":" + sha256(userID + expiry + secret))`. Find three weaknesses, and write it again.
2. **Calculation.** 20 million users, your passwords are stored with SHA-256. You want Argon2id *without* everybody having to log in again. How can both be nested? How long does the conversion take on 16 threads at 104 per second, and what does this tell you?
3. **Design.** A customer wants to search for customers by the last four digits of an encrypted card number. Design it with an HMAC in a separate column. What does somebody learn who has stolen this column, and how do you make it harder?
4. **Explain it.** Why does a salt not have to be secret, and what would be different if all accounts had the same one?

## Common misconceptions

- **"AES-256 is safer than AES-128, so we're fine."** Both are unbroken. The mode and the nonce decide.
- **"A salt makes SHA-256 safe for passwords."** It prevents *one* calculation for all accounts. 38 million attempts per second remain.
- **"Hashed mail addresses are anonymous."** There are only a few billion mail addresses. A laptop tries them all in minutes.
- **"Nobody knows our procedure."** One person leaves the company, and everybody knows it.

## Interview perspective

Nobody expects you to explain AES. They do expect you to choose the right tool from a sentence such as "the client gets a link that's valid for an hour, and we don't want to store it" (HMAC over the path and time, not encryption). Say what the tool promises, and what's missing: "that proves that we made it; I'd put the expiry and the purpose inside". For passwords: Argon2id, why memory matters, and what it costs your own servers.

## Solution to the prediction

(a) **Yes**, without knowing the secret. With HMAC, no. (b) **0.3 seconds**, 37,001 attempts. (c) 38.7 million per second against 249, a factor of 155,000.

## Summary

Every tool promises exactly one thing. A hash has no key, encryption doesn't protect against changes, a signature doesn't say that it's new. Take AEAD with associated data and random nonces, HMAC instead of your own constructions, `crypto/rand` for everything that mustn't be guessed, and Argon2id for passwords. Wrong cryptography works, and all tests are green. That's why the short list is short.

## Further reading

- [Cryptographic Right Answers: Post Quantum Edition](https://www.latacora.com/blog/post-quantum-cryptographic-right-answers/) — Latacora (type: article). A short list with reasons, updated for years.
- [OWASP Password Storage Cheat Sheet](https://cheatsheetseries.owasp.org/cheatsheets/Password_Storage_Cheat_Sheet.html) (type: guide). The current numbers for all methods.
- [NIST SP 800-63B-4](https://pages.nist.gov/800-63-4/sp800-63b.html) (type: standard). Section 3.1.1 about passwords is readable, and settles discussions.
- [Timeless Timing Attacks](https://www.usenix.org/conference/usenixsecurity20/presentation/van-goethem) — Tom Van Goethem and others, 2020 (type: paper). Why noise on the network doesn't help.
