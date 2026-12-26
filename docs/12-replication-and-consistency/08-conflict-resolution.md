---
title: "Both carts are right"
sidebar_label: Conflict resolution
description: "Two copies have accepted different changes. Four ways to deal with it: the last one wins and loses half of the carts something, a union brings back what was deleted, data types that merge by design, and rules of the business. And what no merge can do: keep a limit."
---

# Both carts are right

A customer puts a lamp into their cart on the phone, in the subway. At home, the laptop doesn't know about it yet. They remove a book there. Then the phone is online again. Which cart is right? *Both.* Each device has recorded correctly what the customer did. There is no error to find, but something to **merge**.

As soon as two places accept changes without asking each other, this situation comes. It isn't an exception for the error log. It is part of the design, and somebody will decide it: you, or the default setting.

:::tip[Predict first]
Three devices change a shopping cart, 20 changes in total, and synchronize from time to time. In the end, the copies are merged by the rule "the last change of each item wins", with *perfect* clocks. In what share of the carts is an item missing that somebody added and nobody who had seen this addition removed? 1%, 10%, or 50%?
:::

## What is a conflict?

Two changes are in conflict if **neither has seen the other**. That is what *concurrent* means in [Module 11](../11-distributed-foundations/04-logical-time.md), and it has nothing to do with the clock. Two changes with a day between them are concurrent if the two devices weren't connected on that day.

So there are two separate tasks: *recognizing* a conflict, for which you need version vectors, and *resolving* it. This chapter is about the second.

| Strategy | What happens | What you lose |
|---|---|---|
| **Avoid**: every record has one place that accepts its changes | there are no conflicts | writes from elsewhere take longer, or fail |
| **Last write wins** | one change survives | the other one, silently |
| **Merge automatically**, with suitable data types | both survive | not every rule can be expressed |
| **Keep both and ask** | the application or a person decides | convenience |

The first is the best, and it is often overlooked. In [Chapter 10](./10-geo-replication.md), it is called "home region". First ask whether the conflict has to be possible at all.

## The last one wins

It is the default nearly everywhere, because it always works, in the sense that all copies are equal afterwards. DynamoDB global tables with eventual consistency do it, [for the whole record](https://docs.aws.amazon.com/amazondynamodb/latest/developerguide/global-tables-mrec.html), not for each attribute. Cassandra does it for each column.

`crdtlab` compares the result with what the users did:

| 20,000 carts, three devices, 20 changes | Added, and it vanished | Removed, and it came back |
|---|---:|---:|
| Last change of each item wins, perfect clocks | **50.2%** of the carts | 0% |
| The same, clocks wrong by up to two steps | 50.5% | 0.3% |
| Union of all versions | 0% | **20.6%** |
| OR-Set (see below) | **0%** | **0%** |

Half of the carts, with perfect clocks. "Last" is simply not a good reason. The phone adds a lamp. A minute later, the laptop removes the lamp that was in the cart *from yesterday*, and it doesn't know about the new one. The removal is later, so the lamp is gone. The customer never decided that.

When is this rule fine? If the values replace each other completely and the older one is worthless: a position on a map, a temperature, "last seen". Also for data that never changes after it was created. For everything that *accumulates*, it is wrong.

A second trap is the size of the record. If you store the profile as one JSON document, and two people change the phone number and the address, one of the changes is lost, although they had nothing to do with each other. The smaller the unit, the rarer the conflict.

## Union, and the return of the dead

Amazon's cart did the opposite: it kept both versions and took the union of the items. The [Dynamo paper](https://www.allthingsdistributed.com/files/amazon-dynamo-sosp2007.pdf) says openly what follows from that: an "add to cart" is never lost, but "deleted items can resurface". In the lab, this concerned every fifth cart.

For a shop, that is a reasonable choice. An item too many is seen at checkout. An item too few is lost revenue. But note that this is a decision of the *business*. The engineers' job is to put the question to the right people.

Why does the union bring items back? It sees a cart *with* the book and one *without*. Has the first one not heard of the removal, or has the second one not heard of the addition? The two cases look the same. The set of items contains too little information.

## Data types that can merge

The idea of **CRDTs** (conflict-free replicated data types) is to store exactly the information that is missing. Then a merge function exists with three properties:

| Property | Meaning | So it doesn't matter whether messages ... |
|---|---|---|
| commutative | merge(a, b) = merge(b, a) | arrive in a different order |
| associative | the grouping doesn't matter | take detours |
| idempotent | merge(a, a) = a | arrive twice |

Read the right column. These are exactly the things that a network does. With such a type, *any* way of synchronizing works, at any time, with anybody. In the end, everybody has the same. **[Guaranteed]** This is called *strong eventual consistency*: copies that have seen the same changes are equal, immediately and without asking.

### A counter

Three places count 3,000 events. Of the messages, 2% arrive twice and 1% never:

| Method | Results at the three places |
|---|---|
| Send the total, the last one wins | 1,227 / 1,227 / 1,227 |
| Send "+1" | 3,028 / 3,021 / 3,007 |
| **One entry per place**, merge with the maximum | **3,000 / 3,000 / 3,000** |

```go
type GCounter map[int]int // place -> how many it has counted itself

func (c GCounter) Merge(o GCounter) {
	for place, n := range o {
		c[place] = max(c[place], n)
	}
}
```

Each place changes only its own entry. The sum of all entries is the result. If a message is lost, the next one contains everything. If it arrives twice, the maximum changes nothing. For subtraction, take a second counter and calculate the difference.

You have built this before without the name: it is the reason why Prometheus collects *counters that only grow* and not differences.

### A set

The **OR-Set** (observed-remove) gives each addition its own mark, a pair of place and number, called a *dot*. A removal removes only the marks that *it has seen*. The lamp that was added on the phone has a mark that the laptop doesn't know, so it survives.

What remains is the question of the union: one side has a mark, and the other doesn't. Removed, or not heard of? For that, each copy also remembers up to which number it knows every place. If it knows number 7 of the phone and doesn't have the mark, it must have been removed. If it only knows 6, it hasn't heard of it.

This **version vector** also solves a storage problem. If you kept a marker for each removed item, a set with 10 items would have, after 100,000 additions, **100,000 entries**. With the version vector, there are **13**.

The rule of the OR-Set is "in doubt, the addition wins". There are also sets in which the removal wins. A type doesn't take the decision away from you. It only ensures that everybody decides *in the same way*.

## What no merge can do

A stock has one item left. Berlin sells it, and Madrid sells it. Both counters are merged correctly: the stock is **−1**. Everything is commutative, associative and idempotent, and one customer gets nothing.

A merge happens *afterwards*. It can't prevent what has already been confirmed. That applies to every rule that concerns several changes together:

| Rule | Can be kept without agreement? |
|---|---|
| "The counter contains all events" | yes |
| "An item is in the set if somebody added it" | yes |
| "The text contains the changes of all" | yes |
| "The stock is never negative" | **no**, except with quotas ([Chapter 11](./11-choosing.md)) |
| "Every user name exists once" | **no** |
| "The sum of all shifts covers the night" | **no** |

A useful test is this: imagine two changes that are each permitted alone. Is the rule still fulfilled if both are applied? If yes, you don't need any agreement. If not, no data type will help. Peter Bailis and others have made a precise theory out of it, under the name [invariant confluence](https://www.vldb.org/pvldb/vol8/p185-bailis.pdf).

For texts, there are special types that merge the inputs of several people character by character (Yjs and Automerge, for example). They guarantee that all see the same text. They don't guarantee that the sentence makes sense if two people have rewritten it.

## Merging with the knowledge of the business

Often the best solution isn't a general type but a better model: **store what happened, not the result.**

| State | Events |
|---|---|
| `balance = 80` | `+100 (salary)`, `−20 (card, ID 4711)` |
| two different states: which one? | the union of the events. The IDs prevent duplicates, and the balance is the sum |

Events with unique IDs form a set that only grows, the simplest of all CRDTs. Accounting has been working like this for 500 years: nothing is erased, and an error is corrected with another entry. If this makes the balance negative, there is a *process* for it: a fee, a letter, an apology.

And sometimes asking is right. Git merges most things automatically and shows the rest to a person. It works because the person sees *both versions and their common ancestor*. If you ask your users, show them the same, and not "Conflict. Overwrite? Yes/No".

## What breaks this design?

- **The conflicts are invisible.** With last write wins, nobody counts how much is lost. Count at least how often a write replaces one that it hadn't seen.
- **The metadata grows.** One entry for each device that has ever written something. With browsers as participants, there are millions. Let the *servers* be the places, not the clients.
- **Half of the system merges.** The database has CRDTs, and the search index gets the last state. Now there are two truths.
- **The schema changes.** An old client merges a document with a field that it doesn't know, and throws the field away.
- **Automatic doesn't mean desired.** Two people book the same room. The set of bookings merges beautifully.

## Experiment

```bash
cd projects/labs
go run ./12-replication-and-consistency/crdtlab        # 3 seconds, no server needed
go test ./12-replication-and-consistency/crdtlab       # the three laws, 20,000 random cases
```

Write a cart with *quantities* ("2 × tea") on the basis of the counter. What should happen if the phone increases the quantity while the laptop removes the item? Decide first, and then check whether your type does it. Then break the merge function of the `ORSet` on purpose, by leaving out the check of `Seen`, and look at which test complains.

## Exercises

1. **Classification.** Which strategy fits: like counter, address of a customer, calendar entry, temperature of a sensor, list of participants, account balance?
2. **Theory.** Show with three lines that "add up both values" isn't idempotent, and with that not a usable merge function. How does the G-Counter avoid it?
3. **Design.** A note app has to work offline. Notes have a title, a text and tags. Choose a type for each part, and describe what the user sees after a conflict.
4. **Production.** Find a place in your system where two processes can change the same record without seeing each other. Which strategy is in effect there? Did anybody choose it?

## Common misconceptions

- **"With good clocks, last write wins is fine."** 50.2%, with perfect ones.
- **"CRDTs solve conflicts."** They make everyone reach the same result. Whether it is the desired one is your decision.
- **"Conflicts are rare."** The rate depends on the *time without a connection*. For phones, that is hours.
- **"CRDTs replace transactions."** They can't keep any limit.

## Interview perspective

If you propose several writable regions or offline clients, the next question is about conflicts. First ask which of them can be *avoided*. Then decide for each type of data, and name last write wins with its price. For a counter, describe the G-Counter in two sentences. The strongest point is the limit: "The merged stock can be negative. So either we reserve in advance, or we have a process for apologies."

## Solution to the prediction

**50%.** The clocks aren't the problem. A removal also hits additions that it has never seen, only because it comes later.

## Summary

Changes that haven't seen each other are in conflict, however far apart they are. The best way is to avoid it with one responsible place per record. "The last one wins" makes all copies equal and silently loses what accumulates. A union doesn't lose anything and brings deleted things back. CRDTs store enough additional information to merge in any order and any number of times. But all merging comes afterwards, so it can't keep a limit or a uniqueness rule. For that, you have to ask before, or have a plan for afterwards.

## Further reading

- [A comprehensive study of Convergent and Commutative Replicated Data Types](https://inria.hal.science/inria-00555588/document) — Shapiro et al., 2011 (type: paper). The catalog: counters, sets, graphs, texts.
- [Local-first software](https://www.inkandswitch.com/essay/local-first/) — Ink & Switch, 2019 (type: essay). What becomes possible if every device has a full copy.
- [Coordination Avoidance in Database Systems](https://www.vldb.org/pvldb/vol8/p185-bailis.pdf) — Bailis et al., 2015 (type: paper). Which rules need agreement, and which don't.
