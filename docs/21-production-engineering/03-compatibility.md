---
title: "The customer paid twice, and both versions were right"
sidebar_label: Compatibility and versions
description: "While a rollout is running, your system is a third one that nobody has tested: 378 of 1,024 ways through a shop fail, although each version passes alone. Two releases instead of one, a test that needs 20 customers, and how to get rid of an old interface that others are still using."
---

# The customer paid twice, and both versions were right

*This story is constructed. The effect is measured below.*

A shop remembers each payment under a key, so that a repeated request doesn't charge a second time ([Module 11](../11-distributed-foundations/05-delivery-semantics.md)). Now it opens in Switzerland, and from today on, the key also contains the currency. The team has tested repeated payments. It has even tested whether the new version recognizes orders that the old one has saved.

The rollout is careful, with a canary and 40 minutes of patience, just like in the [last chapter](./02-deployment-strategies.md). During this time, a customer pays on the train. The answer gets lost in a tunnel, and the phone asks again.

The first request went to the new version, and the second one goes to the old. It builds the key as always, finds nothing under it, and charges the card once more.

**Neither version has a fault. The fault only exists while both of them are running.**

:::tip[Predict first]
A customer makes seven requests on the way from the page to the receipt. During a rollout, each request can go to the old or the new version.

(a) Eight ordinary changes. Each version passes all tests if it's alone, and the new one understands everything that the old one has written. In how many of the eight does something go wrong in the mixture? (b) How many customers do you have to send through the mixture until you've found the fault in 99 of 100 cases? (c) How many releases do you need to rename a field in a stored document without anybody noticing?
:::

## A third system

`mixlab` is a small shop with one store and two versions. It sends a customer through all 2⁷ = 128 distributions of the seven requests, once for each change:

| Change in the new version | Goes wrong, of 128 | What the customer sees |
|---|---:|---|
| A new field in the stored order | 48 | the note is gone |
| A field of the stored order is renamed | 48 | can't pay |
| A new status | 48 | can't pay |
| The session cookie has a new format | **62** | logged out |
| The cache entry has a new format | 60 | an error |
| The page asks for a file with a new name | 32 | a broken page |
| The key for repeated payments contains more | 32 | **paid twice** |
| The tax is rounded in another way | 48 | can't pay |

If only the old version is running, no way fails. If only the new one is running, none does either. In the mixture, it's **378 of 1,024**.

Why does nobody think of this? Whoever writes the new version has old data in front of them, and takes care of it. The other direction isn't visible: **the old version gets to see what the new one has written.** And you can't teach it anything any more. It's finished, and it's running.

Three of them are worth a closer look:

- **The note disappears without an error.** The customer writes "please ring twice" on the new page. Then they change the number of shoes, and this request goes to the old version. It reads the order into its struct, which has no field for a note, and writes the whole order back. [Module 14](../14-messaging/12-schema-evolution.md#passing-on-what-you-dont-know) showed this for events. Here it happens in your own table.
- **The cookie is the worst,** because *every* request carries it. Half of the customers are thrown out during the rollout, some of them several times.
- **The price is calculated twice,** once for the display and once for the payment. 3 pairs cost 44.80 according to the old rule and 44.79 according to the new one. The check "has the price changed since you saw it?" is right, and it fires.

### What outlives a request?

A change is only dangerous if something that the new version writes can reach an old one. So go through the things that both share:

| Shared | Easily overlooked |
|---|---|
| Rows and documents | writing back the *whole* document |
| Cache entries | the same key for two formats |
| Cookies, tokens | the browser sends them to anybody |
| Messages in a queue | they can wait for hours |
| Files that the page loads | the page comes from one instance, the file from the other |
| Keys that are *calculated* | repeated requests, partitions, **names of locks** |
| Rules that are applied twice | prices, rights, limits |
| Agreements between instances | "a heartbeat every 5 seconds" |

The last one is an [example from AWS](https://aws.amazon.com/builders-library/ensuring-rollback-safety-during-deployments/): the new version sends its heartbeat every ten seconds instead of every five, and the old ones declare it dead. And the names of locks are particularly mean: if the new version calls its lock something else, then the nightly job runs twice, once per version, and both hold "the" lock.

## Two releases instead of one

The answer is to separate two things that are in the same commit: *understanding* the new form and *writing* it.

| Release | Reads | Writes |
|---|---|---|
| 1: what's running today | old | old |
| 2: **ready** | old and new | old |
| 3: what you wanted | old and new | new |

| Running at the same time | Ways that fail, of 1,024 |
|---|---:|
| 1 and 3 | 378 |
| 1 and 2 | **0** |
| 2 and 3 | **0** |

AWS calls this *prepare* and *activate*. Release 3 is exactly the version that you would've brought out at once. Only release 2 is additional, and it's boring: nothing changes for anybody.

**Between the two, you have to wait for the last instance.** "The rollout is finished" often means that *enough* instances have the new version. The one that got stuck will now see data that it can't read. Ask each one for its version ([Chapter 1](./01-production-readiness.md)), and count.

**Never skip a release.** The promise is always only: this version works together with the one before it. If somebody goes from 1 to 3 because they were on vacation, it doesn't apply. Kubernetes has written down for its own parts [how far apart they may be](https://kubernetes.io/releases/version-skew-policy/). For your service, the pipeline can check it: if anything older than the previous release is running, refuse.

**You also get the way back.** From 3 to 2 is always possible, because 2 can read everything. [Chapter 7](./07-rollbacks.md) builds on this.

Step 3 can also be a switch instead of a release: the code that writes the new form is already everywhere, and a flag turns it on ([Chapter 5](./05-flags-and-configuration.md)). And one day comes the fourth step: throw the code for the old form away. When? Once nothing in the old form exists any more. For a cache entry, that's after its lifetime, for a cookie after its longest duration, for a table after the old rows have been converted ([Chapter 4](./04-online-migrations.md)).

### The cheap exit: a new name

Sometimes one release is enough, if the old version never *gets to see* the new form:

- **Cache:** the new version uses `price2/shoes`. Both have their own entries. But the new cache is empty, and the database feels it.
- **Files:** names with a hash of the content, in a place that all instances use, uploaded *before* the rollout and only deleted weeks later.
- **Cookies:** a second cookie next to the first one.

For data that must exist only once, such as an order, this doesn't work. Then there'd be two truths.

## The test

You probably have an end-to-end test for the most important path. Then you also have a test for the mixture. Start both versions with *one* database, and put a proxy in front of them that throws dice:

```go
// Each request of the test goes to one of the two versions.
func mixed(old, new *url.URL) http.Handler {
	throwDice := func(r *httputil.ProxyRequest) {
		r.SetURL([]*url.URL{old, new}[rand.IntN(2)])
	}
	return &httputil.ReverseProxy{Rewrite: throwDice}
}
```

How often do you have to run it? If a third of all ways fail, then not often. For the eight changes in the lab, between **7 and 17 customers** are enough to find the fault in 99 of 100 cases. Take 20, and log the seed.

Two details decide whether the test is worth anything. The "old" version is the one that's *running in production right now*, and not the previous commit: ask production for it. And add a second pass: first only new, then only old. That's the way back, and it fails in all eight cases if you come back at the wrong moment.

This is what's called an **N−1 test**. It's the cheapest test in this module, and hardly anybody has it.

## When others call you

Inside your service, the mixture lasts for 40 minutes. If other people's programs call you, it lasts for years. [Module 18](../18-testing/04-contracts.md) showed which changes break them, and how to find out who uses what. Most changes can be an addition, and additions don't need a version. For the rest, there are three places for the version:

| Where | Example | What it costs |
|---|---|---|
| In the path | `/v2/orders` | two complete APIs, and the temptation to change *everything* at once |
| In a header, as a date | [GitHub](https://docs.github.com/en/rest/about-the-rest-api/api-versions): `X-GitHub-Api-Version: 2026-03-10` | many small versions, each supported for 24 months |
| Stored for each customer | [Stripe](https://stripe.com/blog/api-versioning): the version of your first request stays yours | the customer needs to do nothing, and you need to do everything |

The place matters less than what it looks like *inside*. If your code asks `if version < 7` in forty places, every version is a product that you maintain. Stripe only has one form inside, the newest. For each change that breaks something, there's a small converter at the edge, which turns the new answer into the previous one. A customer with an old version goes through a chain of them. In six years, that made almost a hundred, and the code inside knows nothing about it.

## How do you get rid of the old one?

Adding a version takes a week. Removing one takes a year, if it's ever done. Four steps, and most people leave out the third one:

1. **Announce it, for machines too.** **[Guaranteed]** There are two headers for it: [`Deprecation`](https://www.rfc-editor.org/rfc/rfc9745.html) says since when something is outdated, and [`Sunset`](https://www.rfc-editor.org/rfc/rfc8594.html) says when it'll be gone. They cost nothing, and hardly anybody reads them.
2. **Count, with names.** Not "3% of the requests", but "these 14 customers, the largest of them 400,000 times a day".
3. **Switch it off for a short time, and on again.** GitHub did it before it stopped accepting passwords for its API. The [announcement](https://developer.github.com/changes/2020-02-14-deprecating-password-auth/) says why: the goal is to trigger alerts on the customers' side. This is called a *brownout*. A mail reaches whoever signed the contract. An error reaches whoever runs the program.
4. **Switch it off**, with `410 Gone` and a link to the instructions.

The third step needs a small calculation. You switch off for an hour at 2 p.m., on five days. A customer's program only runs at 2 a.m. It never notices anything, and breaks on the last day. So **move the hours through the day**: six times four hours cover a whole day. And for the invoices on the first of the month, only a look into the logs helps: what's the longest pause between two calls, for each customer?

## What breaks this design?

- **The mixture never ends.** A canary has been at 5% for three weeks, and in the meantime there have been four releases. Now N−1 has become N−4.
- **An old instance wakes up.** The autoscaler starts new machines from an image that was made last month. Suddenly, version 1 is back, weeks after release 3. The image belongs to the release.
- **Apps on phones.** You can't replace them, so N−1 becomes N−50. For them, everything in the second half of this chapter applies.
- **Nobody takes the last step.** After three years, your code can read five forms, and nobody dares to delete one. Count how often the old branch is used. If it's been zero for a month, delete it.
- **The converter converts wrongly.** A chain of a hundred small steps needs a recorded example for each one, from the time when it was new.

## Experiment

```bash
cd projects/labs
# 1 second
go run ./21-production-engineering/mixlab
# one way that fails
go run ./21-production-engineering/mixlab -show idempotency
```

1. Use `-show` for `field` and `rename`. At which request does it go wrong, and at which one does somebody notice?
2. Add a ninth change: the *name of a lock* under which the nightly job runs. What does the customer see, and which column finds it?
3. Your load balancer always sends the same customer to the same version (*sticky sessions*). Which of the eight faults disappear, and which stay? Think of two customers who share the cache, and of the way back.

## Exercises

1. **Review.** Take the last five changes of a service you know. For each one: what does the new version write that an old one can read? Which of them would have needed two releases?
2. **Design.** You want to encrypt session cookies that have only been signed so far. They live for 30 days. Write down the releases, what each one reads and writes, and how long you have to wait between them.
3. **Calculation.** Your API has 900 customers. 60% call it at least once an hour, 30% once a day at a fixed time, 10% once a month. You switch it off for two hours, on ten days, always at 10 a.m. How many customers notice nothing? Find a better plan with the same 20 hours.
4. **Incident.** Since 14:05, customers have been complaining that they're logged out again and again. The error rate is normal, and a rollout has been running since 14:00. What do you do first? What do you look at afterwards, and which test is missing?

## Common misconceptions

- **"The new version can read the old data, so we're compatible."** That's one direction. During a rollout, you need the other one.
- **"It's only for a few minutes."** At 1,000 requests per second, 40 minutes are 2.4 million requests. And after going back, the new data is still there.
- **"JSON ignores unknown fields, so new fields are harmless."** For reading, yes. Whoever writes the whole document back deletes them.
- **"We'll do a `v2`, and then we'll clean up."** Then you have two APIs. The question isn't whether you can make a v2, but whether you can switch off v1.

## Interview perspective

"How do you change the format of something that's in use?" Begin with the third system: "For a while, both versions run, and the old one will read what the new one has written." Then the two releases: first understand, then write. Name what's shared besides the database: cache, cookies, calculated keys. The sentence "I'd run our end-to-end test through a proxy that throws dice" shows that you've done it. If the question is about public APIs, talk about switching off, and not about the place for the version number.

## Solution to the prediction

(a) **In all eight.** 378 of the 1,024 ways fail. (b) **7 to 17**, depending on the change. (c) **Two**: first one that understands both forms, then one that writes the new one. A third removes the old code later.

## Summary

A rollout creates a system that nobody has tested: two versions that share rows, cache entries, cookies and calculated keys. The new one understands the old one, but not the other way round. So separate understanding from writing, bring out two releases, and wait for the last instance in between. A proxy that throws dice turns your end-to-end test into a test for this. With other people's programs, the same thing takes years, and the difficult part is the end: count with names, switch off briefly at different hours, and then for good.

## Further reading

- [Ensuring rollback safety during deployments](https://aws.amazon.com/builders-library/ensuring-rollback-safety-during-deployments/) — AWS Builders' Library (type: article). Prepare and activate, with the case in which one server didn't get the first phase.
- [APIs as infrastructure: future-proofing Stripe with versioning](https://stripe.com/blog/api-versioning) — Stripe (type: article). The chain of converters, with code.
- [AIP-180: Backwards compatibility](https://google.aip.dev/180) — Google (type: guide). A long list of what counts as a breaking change, and why.
