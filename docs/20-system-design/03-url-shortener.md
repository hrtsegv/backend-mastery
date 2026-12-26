---
title: "42 of 100 random guesses led somewhere"
sidebar_label: "Case study: URL shortener"
description: "The lookup is the easy part of a URL shortener. The length of the code is a security decision, a cache in front of the database saves 0.1% of the waiting time, a permanent redirect hides two of three clicks, and the clicks are twenty times as much data as the links."
---

# 42 of 100 random guesses led somewhere

In 2016, two researchers wanted to know what's behind the short links of a large provider. They didn't attack anything. They let a program make up codes of six random characters and try them, 100 million times. [42% of the codes](https://arxiv.org/abs/1604.02734) led to a real page.

Among them were documents in cloud storage that people had shared with "anyone who has the link". From one such link, the addresses of other files in the same account could be derived, and 7% of the accounts found this way could be *written* by anybody. Another service shortened maps with only five characters. There, people had saved the way from their home to a clinic.

Nobody had broken anything. The addresses were short, that's all.

:::note[Attempt first]
Take 45 minutes and an empty [design sheet](./01-the-design-method.md#the-design-sheet). Companies put short links into mails, text messages, and on posters. There are 30 million new links per month, and each is clicked 100 times on average. The service redirects and counts the clicks.

Predict three things as well. (a) A billion links exist, and somebody tries 1,000 codes per second. How many characters does a code need, so that they find less than one link per day? (b) A visitor on another coast clicks a link. By how many percent does Redis in front of the database shorten the waiting time? (c) The server answers with `301`, and somebody clicks the same link three times. How many clicks do you count?
:::

## The numbers

| | Per month | Average | Peak (a mail to millions) |
|---|---:|---:|---:|
| New links | 30 million | 12/s | 100/s |
| Clicks | 3 billion | 1,200/s | 12,000/s |
| Data: links, 500 B each | 15 GB | | |
| Data: clicks, 100 B each | **300 GB** | | |

After three years, there are 1.1 billion links with 540 GB. The clicks are 11 TB. So the product called "URL shortener" stores twenty times as much about clicks as about links.

And the lookups? 12,000 per second × 90 µs is [about one CPU](./02-building-blocks.md#the-column-to-take-with-you). This system is popular in interviews because it looks like a problem of scale. It isn't one.

**The hard part:** *a short code is a password that's printed on a poster, and it has to work for twenty years.*

## Five ways to make a code

A code has seven characters out of `0-9A-Za-z`, so there are 62⁷ = 3.5 trillion. `shortlab` makes three million links in each of five ways. Every tenth address is shortened twice, by two customers. Then somebody who owns one link tries a million others:

| | One link, the next link | Codes used twice | Links found |
|---|---|---:|---:|
| A counter | `015sU7K`, `015sU7L` | 0 | **1,000,000** |
| A counter, scrambled with a key | `LgqyBAD`, `vXwPlhZ` | 0 | 2 |
| Hash of the address | `6U5VkfO`, `30yc9Cu` | **300,002** | 0 |
| Random, 7 characters | `zx6Lzre`, `4SzyVRI` | 1 | 0 |
| Random, 10 characters | `wOUZw4APlr`, `F4IC51IODx` | 0 | 0 |

With seven characters, one hit in a million tries is what you'd expect, so your zeros, ones and twos may be in other places.

**The counter** gives everything away. Whoever has a link has the one before it. It also tells your competitors how many links you make per day ([next chapter](./04-unique-ids.md)).

**The hash** seems elegant, because the same address always gets the same code. That's the problem. Two customers share one link, so who sees the statistics, and who may delete it? And anybody can hash an address and check whether somebody has already shortened it.

**Random** is the simple solution. Two links can get the same code by chance, so the database decides with a unique index:

```sql
INSERT INTO link (code, target, owner) VALUES ($1, $2, $3)
ON CONFLICT (code) DO NOTHING;     -- 0 rows? take another code
```

With a billion links and seven characters, that happens once in 3,261 attempts. Many published designs have a "key generation service" for this, which makes codes in advance and hands them out. It solves a problem that costs one repetition in 3,000, with one more system that can fail.

**The scrambled counter** is for the case that you can't check. A small cipher maps each number below 62⁷ to another one, and no two collide. It needs a key, and whoever has the key can read the counter. Interesting, and rarely needed.

## How long?

This is a security decision, and it can be calculated. There are 1.08 billion links, and somebody tries 1,000 random codes per second:

| Characters | One code in … works | Found per day | … with a limit on misses |
|---:|---:|---:|---:|
| 6 | 53 | 1,642,810 | 136,901 |
| 7 | 3,261 | 26,497 | 2,208 |
| 8 | 202,167 | 427 | 36 |
| 9 | 12.5 million | 7 | 0.6 |
| 10 | 777 million | one in 9 days | one in 108 days |
| 12 | 3 trillion | one in 95 years | one in 1,137 years |

The last column assumes a limit of 30 wrong codes per hour and address, and an attacker who has 10,000 addresses. The limit helps by a factor of 12. *One more character helps by a factor of 62.* It costs nothing.

So there isn't one answer, there are two kinds of links:

- **The target is public anyway**: a shop, a poster, a campaign. Eight characters are enough. Whoever guesses one sees an advertisement.
- **The link itself is the permission**: a document, a photo album, an unpaid bill. Then it's a password, and a password isn't short. Use 22 characters. Better: the *target* checks who's asking, and the link is only a way to get there.

The customer has to choose, and the default should be the longer one. A design that doesn't ask has chosen as well, namely for everybody.

## What does a visitor wait for?

A new visitor needs a TCP connection, a TLS handshake and one request. These are three round trips, plus DNS. Then the server looks into the database:

| The visitor is | Database | Redis | Server nearby |
|---|---:|---:|---:|
| in the same country, 15 ms away | 45.2 ms | 45.1 ms | 30.1 ms |
| on the other coast, 70 ms | **210.2 ms** | **210.1 ms** | **36.1 ms** |
| on another continent, 250 ms | 750.2 ms | 750.1 ms | 45.1 ms |

Redis shortens 210.2 ms to 210.1. That's what most published designs draw first, and nobody will ever notice it. A server that's *close to the visitor* saves 174 ms.

So if speed matters, copy the links to several places in the world, and let the nearest one answer. Links hardly ever change, so copies are easy, and a copy that's a minute old is fine. If all customers are in one country, leave it. **[Common practice]** A map in the process with the most popular 100,000 links is worth it in any case. It costs one library, and it's the thing that helps when one link is shown on television.

## Permanent isn't meant for you

HTTP has several redirects. `301` and `308` mean "moved permanently", `302` and `307` mean "it's over there for now". The standard allows caches to [store the permanent ones](https://www.rfc-editor.org/rfc/rfc9110.html#section-15.4.2) even if the server says nothing about it. Chrome 159 did this when each link was clicked three times:

| Answer | The server was asked |
|---|---:|
| `301` | **1 time** |
| `308` | 1 time |
| `302` | 3 times |
| `307` | 3 times |
| `301` with `Cache-Control: private, max-age=90` | 1 time within 90 seconds |

With a plain `301`, you don't see two of three clicks. That's annoying. The rest is worse. If the target was wrong, everybody who has clicked once keeps going to the wrong page, and you can't do anything about it. If you find out that the target steals passwords and you block it, it still works for all who've been there.

What do the large ones do? On December 27, 2026, `bit.ly` answered with `301` and `private, max-age=90`, `t.co` with `301` and `max-age=300`, `aka.ms` with `301` and `no-store`, and `youtu.be` with `303` and `no-store`. So it's "permanent, but ask me again in 90 seconds". A search engine sees a permanent move, and the browser remains under control. **[Implementation detail]**

## The clicks

The simple version writes `UPDATE link SET clicks = clicks + 1` during the redirect. For a normal link, that works. For the one on television, 10,000 transactions per second wait for the lock on *one row* ([Module 8](../08-databases/07-locking.md)), and the redirect waits with them.

The redirect must never wait for the statistics. So each server collects in memory, "code X: 4,212 clicks, 3,100 of them from phones", and writes one line per code every second. 12,000 clicks become a few hundred rows, in one commit.

The price: if a server crashes, a second of its clicks is gone. Is that allowed? For statistics, yes. If you're paid per click, no. Then every click goes into a log first ([Module 14](../14-messaging/03-the-log.md)). That's one question to the client, and it decides about a whole subsystem.

Two more things that nobody mentions at the beginning. Many "clicks" are made by programs: mail filters open every link before the reader does. So count them separately, or the statistics are wrong from the first day. And an IP address with a time is personal data in many countries. Turn it into a country and throw it away.

## The architecture

```mermaid
flowchart LR
  V[Visitor] --> E["Redirect servers<br/>map with popular links"]
  E --> P[("PostgreSQL<br/>links, targets with history")]
  E -->|sums, once a second| C[("clicks<br/>per code and hour")]
  K[Customer] --> A[API] --> P
  A --> G{{"Is the target<br/>dangerous?"}}
```

| Rejected | Because | What would change our mind |
|---|---|---|
| Redis | saves 0.1 of 210 ms | the database is half busy with lookups |
| A service for codes | random with a unique index is enough | writes in several regions at once. Then 10 random characters without a check |
| `301` without a header | you lose control | nothing |
| DynamoDB | it would work, since there are only lookups by key. But we already run PostgreSQL | fewer than 500 requests/s. Then it's cheaper |
| Servers around the world | all customers are in one country | the first large customer elsewhere |

**Promises.** Redirects work 99.99% of the time, creating links 99.9%. A new link works everywhere after a minute at the latest, and at once in the region where it was made. A code is never used again, not even after 20 years.

**Attackers.** People will use your service to hide bad addresses. That isn't an exception, it's a part of the product. Check the target when the link is made, and *again later*, since the page behind it can change. Allow only `http` and `https`. New accounts get few links per day. Whoever reports a link gets an answer within an hour, because otherwise the browsers and mail providers block your *whole domain*, with all links of all customers.

**Five failures.**

1. *The database is away.* Popular links still work from the map, and a replica answers the rest. No new links for a while.
2. *One link gets 100,000 clicks per second.* The map answers. The first time, only one request goes to the database ([Module 9](../09-caching/06-stampedes-and-hot-keys.md)).
3. *Somebody scans.* Normally, 1% of the codes don't exist, and now it's 90%. That's the best alert you have. Limit wrong codes per address, and remember the misses, too.
4. *A customer's account is stolen, and all links lead somewhere else.* Every target has a history, and one call sets all of them back.
5. *A wrong address on 100,000 posters.* Change the target. That's why the redirect is a temporary one.

## The promise nobody plans for

In 2018, Google stopped offering its shortener to new users. In July 2024, it [announced](https://developers.googleblog.com/en/google-url-shortener-links-will-no-longer-be-available/) that all `goo.gl` links would stop working on August 25, 2025. More than 99% of them hadn't been clicked in the month before. On August 1, 2025, the plan was changed: links that are still being used will continue to work.

Links like these are in printed books, in scientific papers, on signs in museums. Nobody can change them there. A short link is a promise that you make for *somebody else's* text, and it doesn't end when the product isn't fun any more.

It's cheap to keep it. A billion links are 540 GB, about $125 per month. What costs money is everything around it: abuse, the domain, somebody who's responsible. So decide at the beginning: customers use *their own* domain, so they can move. There's an export. And there's a plan for how it ends.

## Ten times, a hundred times

**At ten times**, there are 11 billion links with 5 TB, and 120,000 clicks per second at the peak. The map in the process answers most of them. Divide the links by a hash of the code ([Module 10](../10-scalability/05-partitioning-and-sharding.md)): there's no query that needs two codes. With the same length, codes are ten times as easy to find, so make new ones a character longer.

**At a hundred times**, the redirects are at the edge of the network, all over the world, with copies of the links. That's still a map. But 300 billion clicks per month are 30 TB of raw events, and *that* is a system of its own: event processing, in the second part of this module.

## What breaks this design?

- **Links that are secrets, and that we don't know about.** The customer clicked on "short", and the document contains salaries. We can only make the longer code the default and say what it means.
- **The map holds blocked links.** A dangerous link has to disappear from all servers within seconds, not after the normal minute. So blocking needs its own fast way ([Chapter 6](./06-feature-flags.md) has one).
- **The domain.** If it isn't renewed, somebody else owns a billion links. It's the most valuable thing in the whole system, and it's in the account of a single person.
- **Counting is a promise, too.** If two reports show different numbers for the same link, customers trust neither.

## Experiment

```bash
cd projects/labs
go run ./20-system-design/shortlab          # 6 s
go run ./20-system-design/shortlab -serve   # port 8320
```

1. Start it with `-serve` and open `http://127.0.0.1:8320`. Click each of the five links three times and look at the table. Then press "reload" on a target page, use another browser, and open a private window. Which copies does each one have?
2. Calculate the table of lengths for your alphabet without `0`, `O`, `1`, `l` and `I`. How much length do you need for the same safety?
3. Replace the scrambled counter's key by a new one while links exist. What happens, and why?

## Exercises

1. **Calculation.** A service has 5 million links with 6 characters. Somebody has 200 servers with 50 tries per second each. How long until half of all links are found? (Remember that tries are repeated.)
2. **Design.** Links should expire after 30 days, and people should then see a friendly page. What do you store, for how long, and what do you do with the code?
3. **Debugging.** The customer's own statistics show 9,000 visitors from a campaign. Yours show 31,000 clicks. Name four reasons, two in each direction, and how you'd check each one.
4. **Reasoning.** A colleague suggests encrypting the target in the code itself, so that no database is needed at all. What gets better, and what becomes impossible?

## Common misconceptions

- **"It's a read-heavy system, so it needs a cache."** Look at what the reader waits for. It's the distance.
- **"Codes needn't be random, there's nothing secret behind them."** That isn't your decision. It depends on what customers shorten.
- **"301 is faster."** For the second click of the same person. The price is that you can never correct it.
- **"We can always shut it down."** Other people have printed it.

## Interview perspective

This is the most common design question, and most answers are the same: counter, base 62, Redis, shards. You stand out if you calculate that one database is enough, and then use the time for the points that are hard. How long is the code, and why? What does `301` cost? Where do 11 TB of clicks go? What happens to a link that leads to a phishing page?

A typical follow-up: "Now two regions create links at the same time." With random codes of ten characters, the check isn't necessary any more, since a collision comes about once in 777 million links. With a counter, you'd have to divide the numbers. The simple decision at the beginning has made the hard question easy.

## Solution to the prediction

(a) **Ten characters**, or nine with a limit on wrong codes. With seven, it's 26,497 links per day. (b) **By 0.05%**: 210.2 ms become 210.1. Somebody who's 70 ms away waits for three round trips, and the database isn't what they're waiting for. (c) **One.** Chrome stores a `301` and doesn't ask again.

## Summary

- The hard part isn't the lookup. It's a public code that has to stay secret enough, and a promise that lasts for decades.
- Random codes and a unique index are enough. One more character is worth more than any limit.
- Look at the round trips before you add a cache.
- Never send a permanent redirect without a time limit. You can't take it back.
- The clicks are the larger system. Don't let the redirect wait for them.

## Further reading

- Martin Georgiev, Vitaly Shmatikov, [*Gone in Six Characters: Short URLs Considered Harmful for Cloud Services*](https://arxiv.org/abs/1604.02734) (type: paper). The story from the beginning. Chapters 5 and 6 show what was behind the links.
- [RFC 9110, section 15.4](https://www.rfc-editor.org/rfc/rfc9110.html#section-15.4) (type: standard). Short, and it answers most arguments about redirects.
- Google, [*Google URL Shortener links will no longer be available*](https://developers.googleblog.com/en/google-url-shortener-links-will-no-longer-be-available/) (type: announcement). Read both the announcement and the correction, as somebody whose links are in a book.
