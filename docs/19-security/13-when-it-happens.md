---
title: "The logs were complete, and we looked in the wrong place for 14 days"
sidebar_label: When it happens
description: "Security in everyday operation: six changes to an audit log against five ways of storing it, what an alarm is worth if one event in a million is an attack, and how many customers you have to inform, depending on what the log contains: 10,000, or 30. Plus the first hour after a leaked key."
---

# The logs were complete, and we looked in the wrong place for 14 days

In October 2023, Okta investigated whether somebody had downloaded files from its support system ([Chapter 2](./02-sessions-and-tokens.md#a-copied-token-is-a-good-token)). They looked through the logs for downloads by the suspicious account, and found none. For 14 days.

Everything had been logged. But if you opened a file through the *case* it belonged to, a different kind of event was written than if you clicked on the tab "Files". The thief had taken the second way. A customer's hint about an IP address led to the right events.

**A log isn't there to be complete. It's there to answer a question that somebody asks on the worst day of the year.** This chapter is about preparing for this day.

:::tip[Predict first]
(a) Somebody with write access to the database deletes the last ten lines of the audit log. The lines are linked by a hash chain with a secret key. Is it noticed? (b) 20 million events a day, 20 of them belong to an attack. A rule finds 95% of them, and raises a false alarm for only 0.01% of the others. You get an alarm. How likely is it that it's real? (c) A service's key was stolen and used for 30 minutes. How many of 10,000 customers do you have to inform? What does that depend on?
:::

## Which log answers which question?

`auditlab` simulates an ordinary day: 10,000 customers, a web service and a billing service that read their data all the time. From 03:00, somebody uses the billing service's stolen key for 30 minutes, and tries the numbers 1 to 60. Half of the attempts are refused. Who has to be informed, if the log contains…

| The log contains | Must be informed |
|---|---:|
| time, and path without the number (`/invoices/{id}`) | 10,000 |
| … and the customer | 5,151 |
| … and who asked (`billing`) | 1,180 |
| … and from which address | 60 |
| … and whether it was refused | **30** |

Each column in the log divides the number of letters. Between "we don't know, so everybody" and "these 30" lie a few bytes per line. In most countries, you also have to report it, in the EU within 72 hours after becoming aware of it, and the report asks for exactly these numbers.

So an entry in an audit log has seven fields:

```json
{"time": "2026-12-26T03:04:11Z",
 "who": "service:billing", "for": "user:7", "key": "k-2024-11",
 "what": "invoice.read", "object": "customer:41/invoice:88",
 "from": "198.51.100.9", "result": "refused", "request": "4bf92f…"}
```

- **`key`**: which session, which token (its *ID*, never the thing itself).
- **`for`**: on whose behalf. Without it, all workers look the same.
- **`result`**: refusals as well. Somebody who tries 60 numbers is most visible by them.

And the lesson from Okta: **write the entry where the data is read, not where somebody clicks.** One function in the data layer, one kind of event, no matter how many ways lead there. Then test it as you would test a feature: do something, and see whether you'd find it.

An audit log is something other than the ordinary log ([Module 15](../15-observability/02-structured-logging.md)). It isn't sampled, it's never dropped, it's kept for longer, and for the most important actions, the action fails if the entry can't be written.

## Who can change the log?

Somebody who has taken over your service will want to clean up. Six changes against five ways of storing it:

| Change | Table | Running number | Hash chain | Chain with key | Sum elsewhere |
|---|:-:|:-:|:-:|:-:|:-:|
| Change one entry | – | – | ✓ | ✓ | ✓ |
| Delete one in the middle | – | ✓ | ✓ | ✓ | ✓ |
| … and number the rest again | – | – | ✓ | ✓ | ✓ |
| … and calculate all sums again | – | – | – | ✓ | ✓ |
| Delete the last ten | – | – | – | **–** | ✓ |
| All sums again, from within the program | – | – | – | **–** | ✓ |

(✓: it's noticed.) In a hash chain, each entry contains the hash of the one before, so changing one changes all that follow. It costs 170 nanoseconds per entry, and it's a nice idea. But whoever can write can calculate the whole chain again. With a secret key, only the program can do that, and *the program is what was taken over*.

And no chain notices when its end is missing. Shorter chains are also valid.

**What helps isn't more mathematics, but another owner.** The entry, or once a minute the last sum, goes to a place where your service may *add* but not change or delete: a storage in a different account with write-once protection, the security team's log service, for certificates and Go modules a public log. The thief of the service would need a second set of rights.

For most companies, it's enough to send the entries away immediately, to an account that only two people can access. The chain is for when somebody *outside* has to believe you.

## What's an alarm worth?

Now somebody should also look at the logs. Rules look for suspicious things and raise an alarm. 20 million events a day, 20 of them belong to an attack, and the rule finds 95% of those. What counts is how often it's wrong:

| False alarms, share | Alarms per day | One is real in | Work, 5 min each |
|---:|---:|---:|---:|
| 1% | 200,019 | 0.01% | 16,668 h |
| 0.1% | 20,019 | 0.09% | 1,668 h |
| 0.01% | 2,019 | **0.94%** | 168 h |
| 0.001% | 219 | 8.7% | 18 h |
| 0.0001% | 39 | 48.7% | 3 h |

A rule that's right for 99.99% of ordinary events produces 2,019 alarms a day, and 2,000 of them are wrong. On the third day, nobody looks any more. **The rate of false alarms decides, not the rate of hits**, because attacks are so rare. This is the *base rate fallacy*, and it's the same calculation as for medical tests.

So good rules look for things that *never* happen in ordinary operation:

- **Impossible things.** The database password is used from an address that isn't one of our services. The admin role changes at 3 a.m. without a ticket.
- **Bait.** A key in the configuration that nobody uses (*canary token*). A customer "Test Testerson" whom nobody has a reason to open. Every access is an alarm, and nearly every alarm is real. It costs an afternoon.
- **Several weak signs together**, per person and day: new country *and* new device *and* an export.

And alarms go to those who can judge them. "Somebody has created an API key in your account. Was that you?" is best answered by the customer.

## The first hour

A bot reports: your cloud key is in a public repository, for 40 minutes now. What do you do, in which order? The wrong order makes it worse. [Module 17](../17-reliability/11-incidents.md) has the roles and the timeline. A security incident has four particularities:

**1. Block first, then understand.** With an ordinary failure, you look for the cause for a while. Here, somebody is working against you while you're looking. Block the key at once, also if a service stops because of it. The exception: if somebody has been inside for weeks, then blocking *one* of five ways warns them. Then prepare everything, and close all five together.

**2. Keep the evidence.** The reflex "delete the machine, start a new one" destroys the memory and the disk. Take the machine out of the network, make a copy, *then* start a new one. Stop the automatic deletion of logs.

**3. Assume that they're reading along.** If somebody has taken over accounts, then don't discuss it in the chat they can open. A second way to talk to each other has to exist beforehand.

**4. What did they leave behind?** The key is blocked. But in those 40 minutes, it was able to create *new* keys, users, roles, webhooks. "What did this key create?" is the question that's forgotten most often, and it's a query in the cloud provider's log.

Then the questions for which you've built the log: since when? What was read? What was changed? How did they get in, and is this way closed? Who has to know: customers, authorities, insurance, partners? The last one isn't decided by engineers, so have the phone number of the person who does.

And practice it. Once a quarter, one hour, in a meeting room: "this message just arrived, what do you do?" Nearly every time, somebody finds that a right or a log is missing.

## Defaults instead of discipline

Everything in this module can be forgotten. What can't be forgotten is what's there when somebody starts a new service:

- A template with timeouts, limits for the body, `CrossOriginProtection`, and headers. The route without a permission doesn't start.
- A type `Secret` that keeps its value behind a pointer and whose `String()` prints `***` ([Module 6](../06-go-production/05-configuration-and-secrets.md)).
- An HTTP client for foreign addresses that checks at the connection ([Chapter 9](./09-ssrf.md)).
- Linters: no `InsecureSkipVerify`, no `math/rand` for tokens, no `text/template` for HTML. `gosec` finds the coarse ones.
- `security.txt` on your web page: where can somebody report a hole? And somebody who reads that mailbox.

**The secure way has to be the shortest one.** If it's longer, people take the other one, not out of malice, but because it's Thursday.

## What breaks this design?

- **The log itself is the leak.** Full tokens, passwords in URLs, names. An audit log contains IDs, and it's a target of its own.
- **The log is full of zeros.** The field `for` exists, and three of nine services don't fill it in. Count empty fields, like errors.
- **Kept for 30 days.** Intrusions are often noticed only after weeks or months. Ordinary logs 30 days, the audit log at least a year.
- **Deletion requests.** Somebody wants their data deleted, and the log contains their name. IDs instead of names solve most of it: delete the assignment, and the log remains correct.
- **Nobody is responsible at night.** Who may block a key at 03:00 on a Sunday, *without asking*? Write it down.

## Experiment

```bash
cd projects/labs
go run ./19-security/auditlab     # under 1 second
```

1. In the simulation, the thief uses not the numbers from 1 to 60, but those of customers whom `billing` would have read at this time anyway. How many letters are there now, with all columns? What does this say about "from which address"?
2. The sum goes elsewhere once per 100 entries. How many entries at the end can somebody delete unnoticed at worst? What does it cost to do it for each one?
3. Change the number of attacks per day from 20 to 2,000, as during an ongoing wave. Which row of the alarm table becomes useful?

## Exercises

1. **Your own service.** Choose one customer and one day. Answer within 15 minutes: who has read their data on this day, and for what reason? Write down what's missing.
2. **Calculation.** A bait record is opened by mistake about once per month by your own staff. Attacks that touch it: once in two years. How likely is it that an alarm is real? Would you keep it?
3. **Incident.** An employee's laptop was stolen, unlocked, two hours ago. Write the first ten actions in order. Which of them can you do *today*, before it happens?
4. **Decision.** You notice that a customer's admin account was probably taken over. Blocking it stops the customer's business; not blocking it may cost their data. You can't reach them. What do you do, and who decides?

## Common misconceptions

- **"We log everything."** So did Okta. Can you *find* it?
- **"The log is signed, so nobody can change it."** The end can always be cut off, and whoever signs can sign anything.
- **"The more alarms, the more security."** Below 1% real ones, it's noise with a pager.
- **"We're done when the key is changed."** What has the old one created?

## Interview perspective

"How would you notice that somebody is misusing your system?" is answered by most with tools. Better: what does *never* happen in ordinary operation, and is therefore a good alarm? Then the base rate, with one calculation in your head: one in a million, and 0.01% false alarms make a hundred wrong ones for each real one. For "what do you do if a key has leaked?", the order is what counts: block, preserve, look for what it has created, find out what was read, inform.

## Solution to the prediction

(a) **No.** A shorter chain is a valid chain. Only a sum that's kept elsewhere shows it. (b) **Below 1%** (0.94%). (c) **Between 10,000 and 30**, depending on which fields the log has.

## Summary

An audit log is made for questions on a bad day: who, for whom, with which key, what, which object, from where, with which result. Write it where data is read, and test whether you find something. Protect it with another owner rather than with mathematics. Build alarms on things that never happen, because attacks are rare and false alarms decide. In an incident: block first, keep evidence, look for what was left behind. And make the secure way the shortest one, because discipline is used up on Thursday.

## Further reading

- [Unauthorized Access to Okta's Support Case Management System](https://sec.okta.com/articles/harfiles/) (type: incident report). The timeline at the end is the best part.
- [Building Secure and Reliable Systems](https://google.github.io/building-secure-and-reliable-systems/raw/toc.html) — Google (type: book, free). Chapters 15 to 18: investigating, planning for the worst, managing the crisis.
- [Transparent Logs for Skeptical Clients](https://research.swtch.com/tlog) — Russ Cox (type: article). How a log can prove that it hasn't changed. Go's checksum database works like this.
