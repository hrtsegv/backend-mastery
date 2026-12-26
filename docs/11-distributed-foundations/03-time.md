---
title: "The later write had the earlier timestamp"
sidebar_label: Time
description: "How wrong the clock of a synchronized machine is, why timestamps can't order events on two servers, how one fast clock makes 81% of the writes vanish, what hybrid logical clocks repair and spread, and what it costs to wait until a timestamp is true."
---

# The later write had the earlier timestamp

A support agent corrects a customer's address. The form says "saved". The page still shows the old address. The agent saves it again, and again. An hour later, it suddenly works.

In [Module 08](../08-databases/14-nosql-access-patterns.md), you saw the mechanism: the database keeps the write with the largest timestamp, and an earlier write came from a server whose clock was fast. Now the questions behind it. How wrong are clocks really? Which decisions can you base on them? And what do systems do that depend on them, such as Spanner and CockroachDB?

:::tip[Predict first]
Server A writes a value and sends a message to server B. B receives it a quarter of a millisecond later and writes, too. Both clocks are synchronized and typically wrong by one millisecond. In what share of all cases does B's write, which is certainly the later one, get the smaller timestamp? Then: five servers write to the same key, and one of them is half a second fast. What share of the writes vanishes?
:::

## What a clock is

A computer clock is a crystal that vibrates, and a counter. The crystal is never exact. How fast it runs away is given in **ppm**, parts per million:

| Drift | 1 minute | 1 hour | 1 day | 1 week |
|---|---:|---:|---:|---:|
| 10 ppm | 0.6 ms | 36 ms | 0.86 s | 6 s |
| 50 ppm | 3 ms | 180 ms | 4.3 s | 30 s |
| 200 ppm | 12 ms | 720 ms | 17 s | 2 min |

Ordinary hardware is somewhere between the first two lines, depending on its temperature. For its data centers, Google calculates with 200 ppm to be on the safe side.

**NTP** corrects this. The client asks a server for the time, measures how long the answer took, and assumes that both ways took equally long. That is an assumption and not a measurement. If one direction takes 60 ms and the other 20 ms, the clock is 20 ms wrong afterwards, and nobody can notice it. The error can be up to half of the round trip.

This is what the laptop on which the labs run says about itself (`clocklab` and `timedatectl`):

```text
synchronized: true
offset at the last correction: -21.6 ms, round trip 80.7 ms
estimated error: 0s, maximum error: 1.2775s
frequency correction: 5.6 ppm = 0.5 s per day
```

"Synchronized: true" and wrong by 21.6 ms at the last check. The maximum error of 1.28 seconds needs an explanation. **[Implementation detail]** systemd-timesyncd sets this value to 0 after each correction, and then the kernel adds 500 ppm, its limit for a clock that it still trusts. So 1.2775 s means: the last correction was 2,555 seconds ago, about 43 minutes. It is a timer, not a measurement. If you want to *know* the error, use `chrony`, which estimates it, and a time source close to you. Cloud providers offer one inside their network.

And the clock doesn't only drift. It **jumps**. **[Implementation detail]** systemd-timesyncd (v255) corrects differences below 0.4 seconds slowly. Larger ones are set at once, forward or *backward*.

## Two servers, one order

A writes, sends a message, B receives it and writes. The second write is caused by the first, so there is no doubt about the order. How often do the timestamps say the opposite?

| Typical error of the clocks | B writes 0.25 ms later | 1 ms later | 10 ms later |
|---|---:|---:|---:|
| 50 µs | 0.0% | 0.0% | 0.0% |
| **1 ms** | **43.1%** | 24.0% | 0.0% |
| 10 ms | 49.3% | 47.2% | 23.9% |
| 100 ms | 50.1% | 49.9% | 47.3% |

With an error of one millisecond, which is good for NTP, timestamps of neighbors are nearly a coin toss. As a rule: **a timestamp can order two events on different servers only if they are clearly further apart than the clocks.** For a report on "orders per hour", that is always true. For "which of these two writes was first?", it is hardly ever true.

You have certainly seen the harmless version of this in your logs: the answer comes before the request.

## One fast server

Now five servers write 100 times per second to one key, each write through a random server. Four have good clocks, one is 500 ms fast. The largest timestamp wins:

> **4,817 of 5,976 writes vanish**, 81%. None of them reports an error.

As soon as the fast server writes, its value has a timestamp in the future. For the next half second, all others write into the past. The bad server doesn't lose anything. It *wins*, always. And its metrics look perfect.

This is the reason to be careful with "last write wins". The name promises an order in time, and what it delivers is an order of clocks. [Module 12](../12-replication-and-consistency/08-conflict-resolution.md) discusses alternatives. Until then: use it for values that are replaced as a whole and that nobody misses, such as "last seen at", and not for anything that a customer has typed.

## Hybrid logical clocks

You can repair one part of this without better hardware. A **hybrid logical clock** (HLC) never goes backward and never gives a smaller timestamp than one it has already seen in a message:

```go
// stamp is the largest physical time seen so far, and a counter for events that share it.
type stamp struct {
	wall  int64
	count int
}

// tick is called for a local event and before sending.
func (n *node) tick(now int64) stamp {
	if p := n.physical(now); p > n.hlc.wall {
		n.hlc = stamp{p, 0}
	} else {
		n.hlc.count++
	}
	return n.hlc
}

// On receiving a message, take the largest of three times: my clock, my last stamp and
// the stamp in the message. If it isn't my clock, increase the counter.
```

If every message carries such a timestamp, then an effect always has a larger one than its cause. In the table above, the HLC gives the wrong order in **0.0%** of the cases, with every clock error. In the experiment with the fast server, no write is lost any more, *if* each writer has read the value that it replaces.

Two limits belong to this:

- **Without a message, it doesn't help.** If the five servers write without having seen each other's values, exactly the same 4,817 writes vanish. The clock can only respect an order that it hears about.
- **A fast clock is contagious.** After the experiment, the four correct servers produced timestamps up to **500 ms in the future**, because they had seen some from the fast one. The order is right and the time is wrong. Therefore a system with HLCs needs a limit. In CockroachDB, it is [500 ms by default](https://www.cockroachlabs.com/docs/stable/cockroach-start), and a node whose clock differs from at least half of the others by 80% of it [stops itself](https://www.cockroachlabs.com/docs/stable/architecture/transaction-layer). That is chapter 2 in practice: better dead than gray.

## Waiting for the truth

Google's Spanner takes a different way. Its clock, **TrueTime**, doesn't return a time but an interval: "it is now between *earliest* and *latest*". With GPS receivers and atomic clocks in every data center, the uncertainty was between 1 and 7 ms when [the paper](https://research.google/pubs/spanner-googles-globally-distributed-database-2/) appeared, on average 4.

With that, a transaction can make its timestamp *true*. It takes `latest` as its timestamp and then waits until this moment has certainly passed everywhere, before anybody can see the result. This **commit wait** takes about twice the uncertainty:

| Uncertainty (±) | Wait per write | Writes per second, if each depends on the one before |
|---|---:|---:|
| 50 µs | 0.1 ms | 10,000 |
| 1 ms | 2 ms | 500 |
| **4 ms** | **8 ms** | **125** |
| 7 ms | 14 ms | 71 |
| 100 ms | 200 ms | 5 |

This table shows why better clocks are worth money: they make a *correct* system faster. With ordinary NTP over the internet, the same idea would need 200 ms per write. Independent writes can wait at the same time, so the limit only concerns dependent ones. And during the replication to other data centers, which takes several milliseconds anyway, a good part of the wait is free.

## Leap seconds, and other days that are different

UTC sometimes inserts a second so that it doesn't run away from the rotation of the Earth. On January 1, 2017, a clock went back by one second in a DNS server of Cloudflare. The program measured a duration as the difference between two times. [The result was negative](https://blog.cloudflare.com/how-and-why-the-leap-second-affected-cloudflare-dns/), a random number function panicked because of it, and at the peak, 0.2% of the DNS queries were affected.

Go reacted. Since Go 1.9, `time.Now()` also contains a reading of the **monotonic clock**, which never goes back, and `time.Since` uses it ([Module 05](../05-go-concurrency/09-time.md)). Two things are left for you to know:

- The monotonic reading is only valid inside one process. As soon as a time has been stored or sent, only the wall clock is left.
- **[Implementation detail]** On Linux, the monotonic clock stands still while the machine is suspended. A laptop or a frozen virtual machine wakes up and believes that no time has passed. A lease that is only checked against this clock is then still "valid".

Many providers hide leap seconds by stretching them over a day ([smearing](https://developers.google.com/time/smear)). Never mix servers that smear with servers that don't: in the middle of the smear, they differ by half a second. The countries behind the metric system [have decided](https://www.bipm.org/en/cgpm-2022/resolution-4) to raise the permitted difference by 2035, so that leap seconds become unnecessary for at least a century.

## Which clock for what?

| You need | Use | Not |
|---|---|---|
| a duration, a timeout | the monotonic clock: `time.Since`, `context.WithTimeout` | the difference between two stored times |
| the time for a human, a log or a report | the wall clock, in UTC | – |
| a deadline for another server | the *remaining time*, "you have 800 ms" | a point in time ([Chapter 6](./06-retries-as-a-protocol.md)) |
| the end of a lease | the clock of the *one* who grants it, and a safety margin for the holder | the clocks of all participants, compared with each other |
| the order of changes to one record | a version number that the database increases | `updated_at` |
| the order of events on several servers | logical clocks ([Chapter 4](./04-logical-time.md)) | timestamps |

The line with `updated_at` is worth a search in your code base. "Give me everything that has changed since 12:00:00" is a very common way to synchronize two systems, and it misses rows: a transaction that began at 11:59:59 and committed at 12:00:01 has the older timestamp and appears after your query. Use a sequence that is assigned in commit order, or read the log of the database ([Module 08](../08-databases/08-wal-and-recovery.md)).

## What breaks this design?

- **The time source fails, and nobody notices.** The clock keeps running, only without corrections. Monitor the offset and the age of the last correction, not whether the service runs.
- **A virtual machine is moved or restored from a snapshot.** Its clock is wrong by seconds until the next correction.
- **Tokens and certificates.** A JWT that was issued "in the future" is refused. That is why libraries allow some tolerance, usually configurable. Accept some seconds, not minutes.
- **The date is wrong by years.** After an empty battery or a broken time server, a server may write a timestamp from the year 2040 into a system in which the largest one wins. Nothing will ever replace it. Refuse timestamps that are clearly in the future.

## Experiment

```bash
cd projects/labs
go run ./11-distributed-foundations/clocklab      # 1 second; reads your clock, changes nothing
```

Look at part 1 on your own machine, and calculate how long ago its last correction was. In part 4, change the offset of the fast server from +500 ms to −500 ms. Predict the lost writes first. Why isn't it the same number?

## Exercises

1. **Estimation.** An office has a time server that is reached with a round trip of 4 ms. The clocks drift by 30 ppm and are corrected every 1,024 seconds. How far can two servers be apart in the worst case? Which events can you order with their timestamps?
2. **Debugging.** In a trace, a service answers 3 ms before it is called. What do you conclude, and what do you *not* conclude? How would you measure the duration of the call correctly?
3. **Code review.** `if token.ExpiresAt.Before(time.Now())` runs on 40 servers. What happens on the one whose clock is two minutes slow? Who notices?
4. **Design.** You export changed orders every five minutes with `WHERE updated_at > $last`. Find two different ways in which this loses rows, and repair both.

## Common misconceptions

- **"We have NTP, so the clocks are equal."** They are equal to within milliseconds on a good day. Nobody tells you about the bad one.
- **"Nanoseconds in the timestamp make it precise."** They make it long.
- **"UUIDv7 or Snowflake IDs give the global order."** They contain a timestamp. They are ordered as well as the clocks are.
- **"HLC solves the clock problem."** It respects causality. For two independent events, it is as wrong as before.

## Interview perspective

If you say "we sort by timestamp", expect the question "whose?". Give a number: some milliseconds inside a data center with NTP, tens of milliseconds over the internet. Then separate the uses. Durations use the monotonic clock, order uses version numbers or logical clocks, and only humans need the wall clock. Strong candidates can explain why Spanner waits, and what that has to do with 4 ms.

## Solution to the prediction

In **43%** of all cases, nearly a coin toss. The quarter of a millisecond between the events is small compared with the difference of the clocks.

With one server that is half a second fast, **81%** of the writes vanish: 4,817 of 5,976. Four fifths of the writes come from the others, and nearly all of them fall into a half second that the fast server has already "used".

## Summary

Clocks drift, are corrected with an unknown error, and sometimes jump. Two timestamps from different servers give an order only if the events are further apart than the clocks, and nobody tells you how far that is. With "last write wins", a fast clock wins. Hybrid logical clocks guarantee that effects come after causes, and spread the error of the fastest clock. Spanner knows the uncertainty and waits for it to pass. For everything else: monotonic time for durations, versions for order.

## Further reading

- [Spanner: Google's Globally-Distributed Database](https://research.google/pubs/spanner-googles-globally-distributed-database-2/) — Corbett et al., OSDI 2012 (type: paper). Sections 3 and 4.1 for TrueTime and commit wait.
- [Logical Physical Clocks and Consistent Snapshots in Globally Distributed Databases](https://cse.buffalo.edu/tech-reports/2014-04.pdf) — Kulkarni et al., 2014 (type: paper). The hybrid logical clock.
- [How and why the leap second affected Cloudflare DNS](https://blog.cloudflare.com/how-and-why-the-leap-second-affected-cloudflare-dns/) — John Graham-Cumming, 2017 (type: postmortem). One line of Go, and one second.
