---
title: "Two clusters became one, and neither of them noticed"
sidebar_label: "P4.3: Security and operation"
description: "Phase 8 of the capstone, first part: who's speaking, and who may do what. Why an epoch is no protection against a liar, what certificates cost, a restart of all brokers that producers hardly notice, a probe that means more than 'the port is open', and a page of capacity."
---

# Two clusters became one, and neither of them noticed

This story isn't constructed. It happened to me while I was writing the [previous chapter](./20-sluice-chaos.md).

I let seven small clusters run at the same time, each with three brokers and its own accidents. All seven had passed an hour before. This time, two of them reported something strange:

```text
B1 shows: offset 750 of partition 0 contains "P4945/0",
which nobody has sent there
```

There's no producer 4945 in this cluster. It exists in the *neighbouring* one. I looked into the files. In the directory of one cluster were the records of both, neatly one after the other, with good checksums, on three disks.

The explanation was one line in a log, 44 times: `bind: address already in use`. Each cluster had chosen free ports, and two of them had chosen the same one. So the broker 2 of one cluster couldn't start. But at its address, somebody answered: the broker 2 of the *other* cluster. Its neighbours sent it records, questions, and votes for the controllers. It understood them all. It's the same program, after all.

No program crashed. No program complained. Two clusters had simply become one.

:::tip[Predict first]
(a) The epoch stops an old leader from writing. Does it also stop a program that *lies* and says "I'm the leader in epoch 99"? (b) You restart three brokers, one after the other. Each one is away for two seconds. 20 partitions, 1,000 batches per second. How many of the batches take longer than 100 ms? (c) All connections get certificates and are encrypted. How much throughput does that cost on your laptop: 5%, 20%, or half of it?
:::

## Milestone 8a: who's speaking?

Look at your interface once more: `Step(from int, message []byte)`. Where does `from` come from?

In the reference broker, the first byte on a new connection says "I'm broker 2". And everybody believes it. That was good enough for the simulation, because the simulation doesn't lie. In a real network, an address says little about who's there. The authors of [KIP-78](https://cwiki.apache.org/confluence/display/KAFKA/KIP-78%3A+Cluster+Id) wrote down in 2016 why Kafka clusters got a name of their own: "sets of hostnames, IP addresses, and ports are not a great way to uniquely identify a cluster as they might change over time". Machines are replaced, and "hosts might be reused in new clusters".

So there are two different problems:

| | The other side is **mistaken** | The other side **lies** |
|---|---|---|
| Example | an address was used again, a configuration was copied, an old disk is in a new machine | a stranger is in the network |
| What helps | a name for the cluster, compared at the beginning | a proof of who you are |
| Costs | 16 bytes per connection | certificates, and somebody who renews them |

**You need the first one in any case, and today.** When the cluster is created, it gets a random name. It's in each broker's data directory, next to the number of the broker. Each connection begins with "cluster `7f3a…`, I'm broker 1, and I'd like to speak with broker 2". If one of the three is wrong, the connection ends, with a message. And if the directory says something else than the configuration, the broker doesn't start.

**The second one is the answer to (a): no, the epoch doesn't help.** It's a number in a message, and anybody can write 99 into a message. All of your protection from phases 3 and 4 is protection against *old* brokers, not against *wrong* ones. An epoch says "I'm up to date". It doesn't say "I'm allowed to".

> Everything that the core believes about a sender has to come from the connection, and never from the message.

With mTLS ([Module 19](../19-security/04-service-identity.md)), the certificate says `broker-2.7f3a….sluice`: number and cluster in one name, signed by a CA that belongs only to this cluster. `from` is then no longer a claim. I built it into the reference and repeated the story on purpose. Broker 2 of the first cluster can't start, and whoever looks for it, brokers and clients, finds broker 2 of the second one. Both clusters are under load for six seconds:

| | Without certificates | With certificates |
|---|---|---|
| confirmed in cluster 1 | 2,366 | 2,422 |
| … of these not there any more | **1,172 records**, all of partition 1 | 0 |
| cluster 2 | has records that nobody has sent there | unchanged |
| Error messages | **none** | two brokers and the stranger, one line each |

*(One run of `TestRealStrangers`. A second one without certificates ended in another way, and not well either: records from strangers in cluster 1.)*

```text
broker 1: whoever is at the address of broker 2 isn't it:
  certificate is valid for broker-2.127.59.189.152,
  not broker-2.127.223.27.17
```

Look at the first line of the table once more. With certificates, the first cluster has confirmed *as much* as without. It has lost one of its three brokers, that's all, and that's exactly what the other two are there for. The wrong answer became a missing answer, and you've been able to live with missing answers since phase 4.

### What does it cost?

I expected to find a price, and found none:

| | Plain | With TLS |
|---|---:|---:|
| closed loop, batches per second | 20,800–30,100 | 22,900–30,200 |
| 2,000 per second, p50 | 6.1–6.4 ms | 6.0–6.5 ms |
| 10,000 per second, p50 | 12.5–16.9 ms | 13.1–21.6 ms |
| 10,000 per second, p99 | 28–121 ms | 48–98 ms |
| processors for all three brokers, at 10,000 | 2.5–2.8 | 2.5–2.8 |

*(Three brokers and the clients on one laptop, 1 KB per batch, three runs each in turns, six for the lines with p50 and p99 at 10,000, on battery.)*

That doesn't mean that encryption is free. It means that it's **smaller than the differences between two equal runs**: at 10,000 per second, the brokers handle some 50 MB/s in total, and a modern processor encrypts gigabytes per second on one core. The disk is the limit here, long before. With 10 Gbit/s and faster disks, measure again. The costs that you'll really feel are elsewhere:

- **The bytes don't go straight from the file into the socket any more.** With `sendfile`, the kernel copies from the page cache into the connection, and your program never sees the data. Encrypted, they have to go through your process, once more per reader. (The reference broker doesn't use `sendfile` at all. So if yours does, *you* will see a difference.) The advantage from [phase 0](./13-sluice-decisions.md#decision-3-what-does-a-batch-look-like) that's left is that nobody has to *understand* them.
- **A certificate expires, and a connection doesn't.** Go checks a certificate during the handshake. A connection between two brokers lives for months. So it goes on with a certificate that expired long ago, and that's bad in two ways: a stolen one works for ever, and a mistake in the renewal shows up weeks later, on the first restart, everywhere at once ([Module 21](../21-production-engineering/08-secrets-and-certificates.md)). Close each connection after a few hours, not all at the same time. Your clients can bear that. You've tested it a thousand times.

## Milestone 8b: who may do what?

The certificate of a client says who it is: `orders.prod`. What it may do is a rule, and rules are few and boring:

| Client | May | Topics |
|---|---|---|
| `orders.prod` | write | `orders` |
| `billing.prod` | read, as group `billing-*` | `orders`, `payments` |
| `operator` | describe, force a leader | all |

Four decisions, each with a reason:

1. **Without a rule, the answer is no.** And the message names what's missing: "`billing.prod` may not read `customers`". Otherwise somebody gives them all rights at three in the morning.
2. **The rules are in the log of the controllers.** So every broker has them, in the same version, and there's an answer to the question "since when?".
3. **It's checked for each question, and not once per connection.** Connections live long, and a right that's been withdrawn should be gone in a second. A look into a map costs nothing compared to the disk.
4. **The name of a group belongs to somebody, too.** That's the one that's forgotten. If anybody may join `billing-main`, they get half of its partitions, and if they move the bookmark, the real members never see these records. No byte was stolen, and invoices are missing.

And one thing isn't a question of rights: **what brokers say to each other** must only be accepted from brokers. A client that sends "want" or "data" is either a bug or an attack. Separate ports make that easy to see, and a check in one place makes it true.

## Milestone 8c: restarting everybody

A security update, a new version, a larger disk: you'll restart brokers much more often than they'll crash. And you know when it happens. That's a great advantage, if you use it.

`TestRealRestart` restarts three brokers, one after the other, under an open load of 1,000 batches per second. Each one is away for two seconds, as with a new container:

| | Slower than 100 ms | Slowest | Leaders afterwards |
|---|---:|---:|---|
| 1. `kill -9`, then a pause of 2 s | 2,893–3,191 of 16,000 | 1.3–1.5 s | 13 / 7 / 0 |
| 2. `kill -9`, wait until all lists are full | 2,657–2,963 of 11,000 | 1.3–1.5 s | 13 / 7 / 0 |
| 3. it says goodbye, then a pause | **0–12** of 16,000 | 69–149 ms | 13 / 7 / 0 |
| 4. it says goodbye, wait until all lists are full | 2–9 of 11,000 | 106–332 ms | 13 / 7 / 0 |
| 5. … and gets its partitions back | 11–16 of 11,000 | 113–194 ms | **7 / 7 / 6** |

*(20 partitions, 3 copies, two runs each, on battery. Nothing was missing in any of them. The line with the pause simply takes longer, so there are more batches.)*

**Line 1 is a crash that somebody has ordered.** The others only notice after a second that the broker is gone. For that second, its partitions have no leader. And the *other* partitions stand still as well: the dead one is still on their list, and nothing is final without it. Every fifth batch is slow.

**Line 3 is one sentence.** On `SIGTERM`, the broker tells the controllers: "consider me dead". They take it off all lists and choose new leaders, as they would after the timeout, only a second earlier. The broker goes on running until it sees that it leads nothing any more, answers its last clients, and ends. In the reference, that's 20 lines, because everything that it needs was there already: the entry `dead` is the same. You're only saying it yourself.

**Waiting for the lists** (lines 2 and 4) isn't about speed, it's about safety. After its return, a broker has to fetch what it has missed. As long as it isn't on the list, one more loss is too many. So the next broker has to wait, and not for two seconds, but **until all lists are full again**. In the lab, that's quick, because little was missed. After ten minutes of absence at 40 MB/s, it's 24 GB. A fixed pause is too long on a good day and too short on a bad one.

:::danger[The lists are full, because nobody has looked yet]
In a first version of this table, the brokers came back immediately. Line 2 was done after 0.3 seconds, for all three of them, and it was the *worst* one. After `kill -9` and a quick start, the controllers haven't even noticed that anybody was gone. So all lists are full, the script is satisfied, and kills the next one. "In sync" is a statement about the past. It's only worth something when the broker has registered **in its new life**. With a goodbye, the list is short *before* the broker ends, and the trap doesn't exist.
:::

**And look at the leaders.** After a round of restarts, the third one leads nothing. Nobody has done anything wrong: it came back last, when everything was already distributed, and nobody dies any more who could leave it something. From the outside, that's "one of our three machines is quiet, and the other two are at their limit". So each partition has a *home*, the first broker in its list of copies, and the controllers bring the leader back when it has been in sync for a while. That costs a very short gap for each partition, once. You find it in line 5, if you look closely.

### In Kubernetes

The state belongs to the broker, so it's a `StatefulSet`: fixed names, each with its own disk ([Module 21](../21-production-engineering/12-project-deployment-pass.md)). Four lines need thought:

- **`readinessProbe` is the question "may the next one go?"** Kubernetes only goes on with the next Pod when this one is ready. If "ready" means "the port is open", you've got line 1 of the table, automated. Ready means: *I'm on the list of every partition of which I have a copy.*
- **`publishNotReadyAddresses: true`** on the headless service. Otherwise you've built a knot: a Pod only gets its name in DNS when it's ready, and it only gets ready when the others can reach it by its name. **[Guaranteed]** [This field](https://kubernetes.io/docs/reference/kubernetes-api/core/service-v1/) exists for exactly this case, "to propagate SRV DNS records for its Pods for the purpose of peer discovery".
- **`PodDisruptionBudget` with `maxUnavailable: 1`**, so that nobody drains two machines at once. It also counts Pods that aren't ready. That's why the probe has to tell the truth.
- **`podAntiAffinity`**: three copies on one machine are one copy.

For your own computer, a `compose.yaml` with three services and three volumes is enough, and it's the better place to begin.

## One page of capacity

Before anybody orders machines, one page with one table. For 40 MB/s from producers, three copies, three days, two groups of readers, six brokers:

| Per broker | How | If one is missing |
|---|---|---:|
| disk | `40 × 3 × 259,200 s / 5`, at most 70% full | 8.9 TB |
| disk, writing | `40 × 3 / 5`, and again for the journal | 48 MB/s |
| network, in | producers `40/5`, and copies `80/5` | 24 MB/s |
| network, out | copies `80/5`, and readers `80/5` | 32 MB/s |
| … while a broker is being repaired | `6.2 TB` in 6 hours, from five others | + 58 MB/s |

Two things are visible here that aren't visible in any graph on a normal day. **You divide by five, and not by six.** And the last line is larger than all the others: the [repair](../20-system-design/10-message-log.md#what-a-machine-weighs) decides about the network, and not the traffic. Whoever plans for normal days has no room for the day on which it matters.

Add what it costs per month and per gigabyte. This number belongs to the topics, not to you: a team that sees that its topic costs 900 € per month finds out by itself that it doesn't need seven days.

## Finished when

- the test with two clusters: the wrong connection is refused, both sides log one clear sentence, and neither cluster has a foreign record
- a client without a rule can neither write, nor read, nor join a group. A withdrawn right is gone within a second, on an open connection
- a client certificate can't be used to say `Step`, and broker 2's certificate can't be used to be broker 3
- all brokers restarted in a row under load, by one command: no batch takes longer than half a second, nothing is missing, and afterwards, everybody leads as much as before
- the same in Kubernetes or Compose, with `kubectl rollout restart` or your own script, and with a broker that's artificially two minutes behind
- a certificate is renewed while everything's running, and no client notices
- the page of capacity is in `DESIGN.md`, with your own measured numbers in it

## Experiment

```bash
cd projects/sluice
go test ./sluicesim -run TestRealStrangers -real -v   # 20 s
go test ./sluicesim -run TestRealRestart -real -v     # 2 min
```

1. Let the brokers come back immediately: `-down 0s`. Predict for lines 1 and 2 whether they get better or worse, and compare with the red box.
2. In your own cluster, give one broker the data directory of another one. What does it say? What *should* it say?
3. Write a client that connects to the port for brokers and says: "I'm broker 1, and I lead partition 0 in epoch 99." With certificates, and without.

## Exercises

1. **Debugging.** After a rolling restart, everything is green. An hour later, the p99 has doubled, on one machine only. No errors. What do you look at first, and what would have prevented it?
2. **Reasoning.** On `SIGTERM`, a broker says "consider me dead". Its message to the controllers gets lost. What happens? And what if it's delivered *twice*, and the second one only arrives after the broker has started again?
3. **Design.** The CA of the cluster has to be replaced. All brokers trust only the old one, and none may be stopped for longer than a normal restart. In which order do you do it?
4. **Decision.** "It's our private network, we don't need TLS between the brokers. It costs throughput." You've measured the number. What do you recommend, and what do you do in any case?

<details>
<summary>Solutions</summary>

1. The leaders. One machine leads more partitions than the others,
   because nobody has brought them home. "Partitions led, per broker"
   is a metric of its own, with an alarm on the difference. Also
   possible: a broker isn't in sync, so all readers and the repair
   come from one machine. Prevented by: the restart is only finished
   when leaders *and* lists are as before.
2. Lost: it repeats it, since it sees in the metadata that nothing has
   changed. After three seconds, it gives up and just ends, and the
   timeout does its job. Twice and late: that's why the entry has the
   *life* of the broker in it, a random number for each start. The
   old message kills an old life that's long over, and the new one
   doesn't care. It's the same trick as everywhere: say *which one*.
3. (1) Give everybody a file with both CAs, the old and the new one,
   and restart in turns. Now everybody accepts both. (2) Give out new
   certificates from the new CA, one broker after the other. (3) When
   no connection uses the old one any more (that's a metric), remove
   the old CA. Trust first, then use, then clean up. Each step can be
   taken back.
4. In any case: the name of the cluster and the number of the broker
   at the beginning of each connection. That costs nothing and stops
   the most frequent case, the mistake. For encryption, it depends on
   who else is in that network, and "nobody" is rarely true for
   longer than two years. With the measured price, I'd switch it on.
   Whoever doesn't want to writes down who may be in this network,
   and who checks that.

</details>

## Common misconceptions

- **"We have epochs, so nobody can pretend to be the leader."** Epochs are for the forgetful. Certificates are for the liars.
- **"The broker is running, so it's ready."** It's ready when the others may do without somebody else.
- **"Graceful stopping is about finishing requests."** Here, it's about handing something over. The open requests are the smaller part.
- **"Restarting is harmless, we have three copies."** You have two at that moment, and one of the two is allowed to have a bad day.

## What breaks this design?

- **The first start.** All brokers are new, there are no controllers yet, and nobody can say what the name of the cluster is. Somebody has to run `sluice init` exactly once. If it runs twice, on two machines, you've got two clusters with the same members.
- **The CA is a single point.** Whoever has its key is every broker at once. It mustn't lie on a broker.
- **Rolling restarts take longer than the time between two of them.** With 100 brokers and four minutes each, it's seven hours. From then on, restart several at once, if they have no partition in common.

## Interview perspective

"How would you secure it?" Many begin with TLS. Begin with the sentence from the interface: *where does `from` come from?* Then tell the story of the two clusters. It shows that identity isn't only a question of attackers, and that you've looked into your own files. For "how do you deploy it?", have two sentences ready: the broker says goodbye before it goes, and the next one waits until the lists are full. And if somebody asks what the readiness probe checks, you know that they've done this before.

## Solution to the prediction

(a) No. The epoch is a number in a message, and a liar can write any number. It protects from brokers that are *late*. Against wrong ones, you need a sender that comes from the connection. (b) With `kill -9`, every fifth one or so, and the slowest takes 1.5 seconds. If the broker says goodbye first, at most 16 out of 11,000. (c) None of the three. The difference was smaller than that between two equal runs, because the disk is the limit and not the processor.

## Summary

- An address isn't an identity. The cluster has a name, and every connection begins with it.
- The sender of a message comes from the connection. An epoch protects from old brokers, a certificate from wrong ones.
- Say goodbye, hand over, and only then end. The next broker waits until the lists are full.
- "Ready" means: the next one may go now.
- Divide by the number of brokers that are left, and look at the repair before the traffic.

## Further reading

- [KIP-78: Cluster Id](https://cwiki.apache.org/confluence/display/KAFKA/KIP-78%3A+Cluster+Id) (type: design document). Short. Read what it says about monitoring: there, the name was needed first.
- [Module 19: Service identity](../19-security/04-service-identity.md) and [Authorization](../19-security/05-authorization.md) (type: chapters in this book). Six clients and six servers, and which pairs are safe.
- [StatefulSets](https://kubernetes.io/docs/concepts/workloads/controllers/statefulset/) — Kubernetes (type: documentation). Look for "Pod Management Policies" and "Forced rollback". The second one is a trap with an old age.
