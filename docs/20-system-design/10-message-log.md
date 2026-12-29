---
title: "Replacing one dead machine took thirty hours"
sidebar_label: "Case study: message log"
description: "A message log for a whole company: 1 GB per second, kept for a week. 100,000 simulated years show that repairing ten times faster makes data loss a hundred times rarer, the bill shows that the journey between zones costs more than the disks, and one question to each team (how old may a message be?) cuts it to a fifth."
---

# Replacing one dead machine took thirty hours

*This story is constructed. The numbers come from the lab of this chapter.*

Friday, five in the afternoon. One of 42 machines dies. Together they hold all messages of a company, three copies of each, in three zones. Nobody gets nervous. A new machine is there after five minutes, and it starts to copy what the old one had: 43 TB. At 400 MB/s, that takes until eleven o'clock on Saturday night.

On Saturday at ten in the morning, a second machine dies, in another zone. The two had 51 partitions in common. Only one copy of those is left, and the rule says that two must exist before anything new is accepted. So these 51 accept nothing. One of them belongs to the orders.

For thirteen hours, nobody can buy anything. There were three copies in three zones, with the recommended settings. Everything had been done by the book.

:::note[Attempt first]
Take 45 minutes and an empty [design sheet](./01-the-design-method.md#the-design-sheet). A company produces 1 GB of messages per second, already compressed. On average, three systems read each of them, and they're kept for a week. There are 300 teams, 2,000 topics, and three zones in a cloud. [Module 14](../14-messaging/index.md) explains how a log works: partitions, leaders, copies, groups of consumers. Design the platform: the machines and disks, what a team has to say about a new topic, and how you'd replace a machine on a Friday evening.

Predict as well: (a) Where does most of the money go: machines, disks, or the journey between the zones? (b) If the repair is ten times as fast, how much rarer is it that three machines are away at the same time?
:::

## The hard part

*Data has weight. Whatever has to be copied needs hours, and during these hours, the next machine may fail.*

A machine is replaced in minutes. What was on it is replaced at the speed of a network. So the most important number of a cluster isn't its throughput. It's the terabytes on one machine, divided by the speed at which they can be copied.

## What a machine weighs

A week of 1 GB per second is 605 TB, and 1.8 PB in three copies. On 42 machines with 56 TB of hard disks each, that's 43 TB per machine. How long until everything has three copies again?

| After one machine died | Hours |
|---|---:|
| One new machine copies everything, 400 MB/s | **30.0** |
| The 13 others in its zone take a part, 300 MB/s each | **3.1** |
| One new machine, but only the last 6 hours are on it | 1.5 |
| The disk is in the network and moves to a new machine | 0.2 |
| The machine had no data | 0 |

Then `weightlab` plays 100,000 years. Each machine fails once in two years **[our assumption]** and is restarted once a month for updates:

| Repair | Two are away, in different zones | For how long | Three are away |
|---|---:|---:|---:|
| 30 hours | 1.1 times per year | 13.3 h | once in **88** years |
| 3.1 hours | 0.24 times per year | 43 min | once in **11,111** years |

The same 42 machines, the same three copies. The repair is ten times as fast, and losing data is more than a *hundred* times rarer, because two more failures have to fall into the shorter time. **Safety doesn't come from the number of copies alone. It comes from how fast you make the next one.**

And the second line costs nothing. It's only a different arrangement: not one machine that takes over 43 TB, but 13 that take 3.3 each. (All 41 others would be faster still. But each zone has one copy, so only the same zone may help.) Kafka doesn't do that by itself. Its documentation says that [new machines get no old data](https://kafka.apache.org/44/operations/basic-kafka-operations/) until somebody moves it.

## The bill

Now the same service in five designs, per month, in thousands of dollars:

| | Machines | Disks | Between zones | Objects | All | If zones were free |
|---|---:|---:|---:|---:|---:|---:|
| 1. Own disks, a week | 32.2 | – | **140.2** | – | 172.4 | 32.2 |
| 2. Network disks, a week | 9.4 | 181.4 | 140.2 | – | 331.0 | 190.8 |
| 3. Six hours on disks, the rest in object storage | 9.4 | 6.5 | 140.2 | 13.4 | 169.4 | 29.3 |
| 4. Everything in object storage | 10.3 | – | 0 | 15.2 | **25.5** | 25.5 |
| 5. 5% as in line 3, 95% as in line 4 | 10.3 | 0.3 | 7.0 | 15.1 | **32.7** | 25.7 |

**[Approximation]** AWS list prices from December 2026. A gigabyte that crosses a border between zones costs two cents.

Look at the third column. Each message travels to its leader, which is in another zone two times out of three, and then to two more copies. **The journey costs more than the place.** Keep the data for one day instead of seven, and line 1 only falls from 172 to 152.

And look at the last column. Where nobody charges for traffic between zones, on Azure for example or in your own data center, lines 1, 3 and 4 cost nearly the same. So the new design isn't an answer to a technical problem. It's an answer to a price list. Know which of the two you're solving.

## The bytes don't have to visit the one who decides the order

How can line 4 get rid of the journey? In a classic log, the leader of a partition has two jobs. It stores the bytes, and it says who's first. The second job needs exactly one place. Because of that, all the bytes travel there too.

But only the *order* needs one place. So separate them:

1. Any machine in your own zone takes your messages. It collects those of many partitions for 250 ms and writes them as **one file** into object storage, which keeps it in several zones.
2. Then it sends a note to a small database: "file 7118, bytes 0 to 81,000, partition 12, 300 messages".
3. The database gives them their numbers, 5,001 to 5,300. *Now* the messages are confirmed.

The bytes are 1 GB per second. The notes, for 10,000 batches with 100 bytes each, are 1 MB. The order is a thousand times lighter than the data. That's why it's worth asking, in every design, which of your boxes needs to see the bytes and which only needs to know about them.

The machines now have nothing of their own. If one dies, clients use the next one. If you need a third more, you start a third more. Several products work like that, and the Kafka project [accepted the idea](https://cwiki.apache.org/confluence/display/KAFKA/KIP-1150:+Diskless+Topics) in March 2026, as a choice for each topic. The announcement of version 4.4 from October doesn't mention it yet.

### What it costs

Time. Files have to be collected, and every file is a request that costs money:

| Collect for | Files per second | MB per file | Requests per month |
|---:|---:|---:|---:|
| 5 ms | 6,000 | 0.17 | **$97,761** |
| 50 ms | 600 | 1.7 | $9,776 |
| 250 ms | 120 | 8.3 | $1,955 |
| 1,000 ms | 30 | 33 | $488 |

Fast *and* cheap isn't on the list. A provider of such a system [names about 400 ms](https://www.warpstream.com/blog/kafka-is-dead-long-live-kafka) for 99% of the writes, and about a second until the message is read. That's a vendor's number, and an honest one, since it's their weak side.

## One question for every topic

So the platform asks each team only one thing that matters: **how old may a message be when it arrives?**

| Topic | May be | Class |
|---|---|---|
| Orders, payments, "log out all devices" | 50 ms old | fast |
| Stock that a customer sees | 50 ms | fast |
| Clicks, logs, measurements | seconds | cheap |
| Copies of tables for reports | minutes | cheap |

Usually, the fast topics are many, and they're small. If they're 5% of the bytes **[our assumption, count yours]**, the bill is 32.7 instead of 169.4. That's line 5, and it's our design.

## The architecture

```mermaid
flowchart LR
  T["Topic:<br/>ten lines from<br/>its team"] --> Q{"How old<br/>may it be?"}
  Q -->|50 ms| F["Fast clusters<br/>leader, 3 copies,<br/>6 hours on disks"]
  Q -->|1 s| B["Cheap clusters<br/>machines<br/>without data"]
  F -->|older parts| O[("Object storage<br/>a week")]
  B -->|files| O
  B -->|notes| N[("Order<br/>a small replicated<br/>database")]
```

```yaml
topic: orders.placed
owner: team-orders
max_age: 50ms                # decides the class
keep: 7d
key: customer_id             # what has to stay in order
schema: orders/placed/3
personal: [email]            # encrypted, one key per customer
write_at_most: 5 MB/s
readers: {billing: 20 MB/s, search: 20 MB/s}
```

**How many clusters?** LinkedIn had [more than 100, with over 4,000 machines](https://engineering.linkedin.com/blog/2019/apache-kafka-trillion-messages), so about 40 in each. A cluster is an accident with a border. When one is full, new topics go to the next one, and no topic is ever divided between two.

| Rejected | Because | What would change our mind |
|---|---|---|
| Own disks for a week (line 1) | 30 hours of repair, and 140,000 dollars for the journey | your own data center, where the journey is free |
| Network disks for a week (line 2) | the most expensive line. Its advantage is that a disk survives its machine | keep only hours on them. That's line 3 |
| Everything in object storage (line 4) | orders would wait half a second | nobody needs less than that |
| One large cluster | one wrong setting stops all 300 teams | fewer than 20 machines |
| Each team has its own | 300 clusters that nobody can repair on a Friday evening | separate companies, or laws that demand it |

**Promises.** What's confirmed exists in at least two zones. Messages with the same key arrive in order. They stay for seven days. 99% arrive within 50 ms, or within 2 seconds in the cheap class. We don't promise that each arrives exactly once. The reader has to [deal with that](../14-messaging/06-consumers.md).

**Five failures.**

1. *A machine dies.* In the fast class, it held 2 TB, and the others in its zone copy them in a quarter of an hour. In the cheap class, nobody has to do anything.
2. *A zone dies.* Two copies are left, so writing goes on. But two thirds of the machines now do all the work. So nobody may be busier than 60% on a normal day.
3. *Object storage refuses.* The cheap class confirms nothing, so producers need [a buffer of their own](../14-messaging/09-lag-and-backpressure.md#and-the-producer). In the fast class, old parts can't leave the disks. There's room for 24 hours, not for six. S3 once needed [more than four hours](./14-object-storage.md).
4. *The database for the order is away.* All bytes arrive, and nobody may confirm them. It's small, so three or five copies in [consensus](../13-consensus-and-coordination/index.md) are affordable.
5. *A team sends twenty times as much.* Its limit slows down its own producers, and nobody else's.

**Attackers.** The log knows everything. Whoever may read all topics reads the company. So permission is given per topic, for reading and writing separately. And a log can't forget one customer. That's why personal fields are encrypted with a key for each customer, and [the key is what you delete](../14-messaging/11-event-sourcing-and-cqrs.md).

**What we watch.** For how long the oldest partition has had fewer than three copies: the time, not the number. The age of messages on arrival, against each topic's promise. The hours until the disks are full. And one line that hardly anybody has: terabytes per machine divided by copy speed. If it says more than three hours, the next topic goes to a new cluster.

## Ten times, a hundred times

At **10×**, the journey alone would cost 1.4 million dollars per month in line 1. Our mixture needs about ten clusters. Growing is the same problem as repairing: a third more machines means moving 477 TB for 32 hours if a week is on the disks, and 17 TB for one hour if it's six hours. The cluster has this extra work exactly when you're growing because it was too busy.

At **100×**, one team can be as large as this whole company. It gets clusters of its own.

And at **a hundredth**, 10 MB per second, all five designs cost between 2,200 and 4,200 dollars. Three machines or a managed service are enough. Most companies are here. No classes, no meeting.

## What breaks this design?

- **The price list changes.** If traffic between zones becomes free tomorrow, the second class loses its reason. Write that into the decision.
- **"A second is fine."** Two years later, somebody builds a checkout on a cheap topic. The class is part of the contract, and changing it means moving the topic.
- **Failures aren't independent.** The simulation rolls dice for each machine. In reality, a bad update or a series of bad disks hits many at once. The real numbers are worse than the table.
- **Three copies of the same mistake.** If somebody deletes a topic, it's deleted three times, very reliably. Copies [aren't a backup](../12-replication-and-consistency/01-why-replicate.md).

## Experiment

```bash
cd projects/labs
go run ./20-system-design/weightlab     # 4 s
```

1. The machines are older and fail four times as often (`perYear`). Predict how much more often three are away at the same time, and then look.
2. Your company produces 10 MB per second (`arrives`). Which line would you choose, and how long would you discuss it?
3. Keep the messages for one day instead of seven (`keep`). Which lines become much cheaper, and which hardly?

## Exercises

1. **Calculation.** A machine holds 12 TB, and a new one copies 250 MB per second. How long is the repair? It should take two hours at most. Name three different things that you could change, with numbers.
2. **Decision.** Fast or cheap: (a) stock for the checkout, (b) access logs, (c) "this account is locked", (d) temperatures from 100,000 sensors with an alarm after ten seconds?
3. **Debugging.** A new team reads the whole week from the beginning. Since then, writing an order takes 300 ms instead of 5. No machine is broken, and the network has room. What's happening on the disks, and in which of the five designs would it not happen?
4. **Design.** Object storage has refused everything for two hours. Write down what you do in the next hour, for each class, in order. When do you start to throw away logs?

## Common misconceptions

- **"Three copies are safe."** With the same three copies, you lose data once in 88 years or once in 11,000. The repair decides.
- **"Disks are the expensive part."** In a cloud with several zones, it's the way between them.
- **"It's too busy, so let's add machines."** First they make it busier.
- **"A log in object storage is a slow Kafka."** It's a different division of work. The machines keep nothing, so nothing has to be repaired.

## Interview perspective

"Design Kafka" is usually answered with partitions, leaders and offsets. Say that in five minutes, and then calculate how many terabytes are on one machine and how long it takes to replace it. That number leads to everything else: shorter times on disks, many machines that help, and old data in object storage. If you want to go further, ask how old a message may be. An interviewer who works in a cloud knows the bill between zones and will be pleased that you do too.

## Solution to the prediction

(a) **The journey between the zones**, 140,000 of 172,000 dollars per month in the classic design. (b) **More than a hundred times rarer**, once in 11,111 years instead of 88. Two more machines have to fail while the first is still being repaired. If this time is a tenth, each of the two has a tenth of the chance.

## Summary

- Calculate terabytes per machine divided by copy speed. That's how long you live with one copy less.
- Ten times faster repair makes loss a hundred times rarer. Let many machines help.
- Between cloud zones, the journey costs more than the place.
- Only the order needs one place. The bytes can take another way.
- Ask every team how old a message may be. The answer chooses the design.
- One of these brokers, from the first file to the last guarantee, is [Project P4.3](../22-advanced-projects/12-project-sluice.md).

## Further reading

- Apache Kafka, [*KIP-1150: Diskless Topics*](https://cwiki.apache.org/confluence/display/KAFKA/KIP-1150:+Diskless+Topics) (type: design document). Read "Motivation" and "Rejected Alternatives", and compare them with the table above.
- Richard Artoul and Ryan Worl, [*Kafka is dead, long live Kafka*](https://www.warpstream.com/blog/kafka-is-dead-long-live-kafka) (type: article by a vendor). It calculates the bill step by step. Check each number, and ask what a competitor would write.
- LinkedIn, [*How LinkedIn customizes Apache Kafka for 7 trillion messages per day*](https://engineering.linkedin.com/blog/2019/apache-kafka-trillion-messages) (type: article). What changes when you operate a hundred clusters: maintenance modes, slow restarts, and controllers that run out of memory.
