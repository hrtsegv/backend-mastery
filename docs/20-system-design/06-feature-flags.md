---
title: "An old flag was used again, and it cost 460 million dollars"
sidebar_label: "Case study: feature flags"
description: "Switching something off has to take a second, and switching it on should take a week. How a change reaches 60,000 servers, why an open connection leaves 619 of them behind for ever, how a request sees both states at once, who's in the 5%, and why a flag needs a date on which it dies."
---

# An old flag was used again, and it cost 460 million dollars

Knight Capital traded shares for its customers. In 2012, it built a new feature and needed a switch for it. There was an old switch that hadn't been used for nine years, for a function called "Power Peg". So the old code was replaced by the new code, and the flag was used again.

The new version was copied to eight servers by hand. One was forgotten, and nobody noticed. On August 1, the flag was switched on. Seven servers did the right thing. The eighth found the old code that had once belonged to this flag. That code had been changed in 2005, and nobody had tested it since. It sent orders into the market, again and again, without noticing that they'd been filled long ago.

212 small orders became more than 4 million trades within 45 minutes. The company [lost over 460 million dollars](https://www.jrvarma.in/blog/Y2013/Knight-Capital.html) (the page quotes the order of the US regulator).

Everything that this chapter is about was missing there: a name that's never used again, a date for deleting old code, and an answer to the question "which servers have which version?".

:::note[Attempt first]
Take 45 minutes and an empty [design sheet](./01-the-design-method.md#the-design-sheet). [P2.1](../06-go-production/15-project-config-service.md) is a flag service for one company with 200 servers. Now it's 60,000 servers in six regions, 400 developers, 3,000 flags, and browsers and phones too.

Predict as well: (a) Every server has an open stream to the service. During a day, 2% of these connections die without anybody noticing. A flag is switched off. How many of the 60,000 servers never hear about it? (b) 20 features are at 5% each, chosen by `hash(customer) % 100 < 5`. How many of 100,000 customers have none of them? How many have five or more?
:::

## The hard part

*A flag is a change to production that no test has seen, that anybody can make, and that's everywhere within a second.*

It's needed for two opposite purposes. When something is on fire, **off** must take one second. When something is new, **on** should take a week. A design that treats both the same way is either too slow or too dangerous.

## Off: how does a change arrive?

The value itself is in the memory of every process. A check costs nanoseconds and never asks the network. That's settled since P2.1. The question is how 60,000 copies learn about a change. `flaglab` sends it from one origin through six regions and 60 relays:

| | Half know after | 99% | The last one | Wrong after 10 s | Messages/s if nothing changes |
|---|---:|---:|---:|---:|---:|
| Asks every 60 s | 30 s | 59 s | 60 s | 50,059 | 1,000 |
| Asks every 10 s | 5 s | 10 s | 10 s | 197 | 6,000 |
| Stream | 0.11 s | never | **never** | **619** | 0 |
| Stream, asks every 5 min too | 0.11 s | 0.16 s | 300 s | 563 | 200 |
| Stream with a heartbeat | 0.12 s | 0.19 s | 0.20 s | **0** | 4,000 |
| Heartbeat, and asks | 0.10 s | 0.17 s | 0.19 s | 0 | 4,200 |

<small>A simulation. Assumption: 2% of the connections per day die silently, because something in between has forgotten them. A process is up to one day old.</small>

The stream looks like the best solution. Half of the servers know after 0.11 seconds. And 619 *never* find out, until somebody restarts them. The reason is the nature of flags. For hours, there's nothing to say. So for the client, a dead connection looks exactly like a quiet one ([Module 3](../03-networking/03-tcp-connections.md)).

Two things help. The relay sends a sign of life every 15 seconds, and whoever hasn't heard one for 40 seconds connects again. And in addition, everybody asks every few minutes, for the case that nobody has thought of.

The third thing is the most important one, and it doesn't make anything faster: **every server reports which version it has.** Then "is it off?" isn't a hope but a query. With this one number on a screen, somebody would have seen the eighth server.

**[Approximation]** For comparison: at Facebook in 2015, it took about [14.5 seconds](https://research.facebook.com/file/877841159827226/holistic-configuration-management-at-facebook.pdf) from the commit to all servers. 4.5 of them were the way down the tree, to hundreds of thousands of servers on several continents.

### Everywhere, but not at the same moment

In our simulation, each request goes through four services, and each looks at its own copy of the flag. There are 8,000 requests per second. How many saw "on" in one service and "off" in another?

| | Requests with both states |
|---|---:|
| Asks every 60 s | 288,574 |
| Stream | 195,990 |
| Stream with a heartbeat | 526 |
| Decided once, at the entrance, and passed on | **0** |

Mixed requests cause the strangest errors: the first service has calculated the price in the new way, and the third one checks it in the old way. No log contains a mistake, since each service did the right thing.

So a flag belongs to *one* service. If it has to work in several, the first one decides and sends the decision along in a header, like a trace ID ([Module 15](../15-observability/05-tracing.md)). The others don't look at their own copy at all.

One thing no flag can take back: data. What the new code has written, the old code has to be able to read. Otherwise "off" is the second accident.

## On: who's first?

"For 5% of the customers" sounds clear. There are at least three ways to choose them, and two are wrong:

```go
// FLAWED: do not copy
rand.IntN(100) < 5          // a new decision for each request
hash(customer) % 100 < 5    // the same 5% for every flag

// stable, and different for every flag
hash(flag + "/" + customer) % 10_000 < 500
```

With dice, 64% of the customers see the new thing come and go within 20 requests. The second way is stable, but look at what happens with 20 flags at 5% each:

| 100,000 customers | Have none | Have 5 or more | The most for one customer |
|---|---:|---:|---:|
| `hash(customer)` | 95% | 5.01% | **20** |
| `hash(flag, customer)` | 36% | 0.22% | 7 |

With the second way, the same 5,000 customers test *all* of your unfinished work, forever. They have the worst product that you've got, and they don't know why. The experiments also influence each other, so none of the results is worth anything.

The third way has another property: if you go from 5% to 10%, everybody who had it keeps it. A colleague who puts the percentage into the hash "to mix it better" takes it away from 89% of them. **[Common practice]** And choose the right unit. If your customers are companies, use the company. Otherwise two colleagues sit next to each other and see different buttons.

## A flag is a deployment

At Facebook, [16% of the serious incidents](https://research.facebook.com/file/877841159827226/holistic-configuration-management-at-facebook.pdf) in three months had to do with configuration. No compiler looks at a flag. So treat a change like code:

- **Check it.** Does the flag exist? Is 100 meant, or 1.00? And show what it does before it does it: "12,400 of 240,000 customers, 3 of them with a contract".
- **On goes in steps**: 1%, 10%, 50%, 100%, with a pause after each one. If errors or latency rise for those who have it, compared with those who don't, it goes back by itself.
- **Off goes at once.** Everybody on call may do it, without asking and without a review. That's the reason why it's there.
- **Write down** who, when, why, and what it was before. In the next incident, the first question is "what has changed?".

There are different kinds of flags, and they shouldn't live equally long:

| Kind | Lives for | Who changes it | Default in the code |
|---|---|---|---|
| Release: is the new thing on? | weeks | the team | the old behavior |
| Experiment: which of two is better? | weeks | product | the old one |
| Emergency switch: turn off what isn't essential | for ever | who's on call | on; tested every month |
| "Has paid for the large plan" | – | sales | **not a flag.** It belongs in the database |

### The date on which it dies

A flag is an `if` in your code. Twenty of them make a million combinations, and you test two. ([Module 21](../21-production-engineering/05-flags-and-configuration.md) shows which few tests find most of the faults.) After the last step to 100%, one half of the `if` is dead code that still compiles. Knight's was nine years old.

So every release flag gets an end when it's born: an owner, and a date six weeks ahead. After that date, there's a ticket, and then the tests of the team that owns it fail. And **a name is never used again**. The service keeps the names of deleted flags and refuses them. That's one line of code, and it would have been worth 460 million dollars.

## The architecture

```mermaid
flowchart LR
  U[People] -->|check, steps, history| A[Flag service]
  A --> D[(PostgreSQL)]
  A --> R1[Region] --> L1[Relays] -->|stream, heartbeat| P["60,000 servers:<br/>copy in memory<br/>and on disk"]
  P -.->|my version| A
  R1 --> E["Evaluation<br/>for browsers and phones"] -->|only results| B[Browsers, phones]
```

**Browsers and phones** get only results, never the rules. The rules contain the names of customers and of things you haven't announced. A phone is also offline for days and keeps old values. So a flag can switch something off there, but only "soon". Facebook's phones asked once per hour, with an additional push for emergencies.

| Rejected | Because | What would change our mind |
|---|---|---|
| Ask the service for each check | a round trip, and its failure stops everything | nothing |
| A table that every server reads each 10 s | 60,000 servers are 6,000 queries/s, and off takes 10 s | **fewer than 1,000 servers. Then it's the right design** |
| Environment variables and a restart | off takes as long as a deployment | nothing that has to be switched off fast |
| Buying it | 60,000 servers are expensive, and we want no dependency outside | most companies should buy it, behind a neutral interface such as [OpenFeature](https://openfeature.dev/) |

**Promises.** A check always has an answer, in less than a microsecond, even if the service has been gone for days. Off reaches 99.9% of the servers within a second and all of them within a minute. A restarted server begins with the last values it had.

**Five failures.**

1. *The service is away.* Nothing changes, literally. Every server keeps its copy, and a new one takes the copy from the disk or from its image ([P2.1](../06-go-production/15-project-config-service.md#the-sdks-refresh-and-failure-model)).
2. *A relay is cut off and keeps serving old values.* Its version is behind, so an alert fires for "older than a minute", and the clients choose another relay.
3. *A mistake sends an empty list.* A client doesn't accept a list that has suddenly lost half of its flags. The [next chapter](./07-service-discovery.md) is about this kind of doubt.
4. *The default in the code is "on".* A new server without a copy shows the unfinished feature for a second. The default is always the old behavior.
5. *Two flags depend on each other.* Nobody knows until one of them is switched off. If B needs A, then it's one flag with three values.

**Attackers.** Whoever can switch flags can switch off the fraud check. So flags have permissions, important ones need two people for "on", and the history can't be deleted.

**What we watch.** The version of each server, the age of the oldest copy, flags beyond their date, and flags that nobody has asked for in a month.

## Ten times, a hundred times

600,000 servers are one more level in the tree, and the origin doesn't notice. What grows faster is the *list*. 3,000 flags are about 1.5 MB. If every change sent all of it to 60,000 servers, one change would be 90 GB. So send only what's changed, and give each service only the flags that it uses. With 30,000 flags, the second part isn't optional any more.

## What breaks this design?

- **The flag that nobody dares to delete.** The date helps only if somebody is responsible. An owner who has left the company is nobody.
- **The flag as a database.** "Blocked customers" is a list with 40,000 entries now, in a flag, on every server, in every stream. Set a limit of a few kilobytes on the first day.
- **The emergency switch that has never been used.** The code behind it has changed ten times since. Switch it once a month, on purpose.
- **Off isn't safe either.** Turning the new thing off sends all its load back to the old one, which has been asleep for weeks.

## Experiment

```bash
cd projects/labs
go run ./20-system-design/flaglab     # 2 s
```

1. Set `silentPerDay` to 0.001, one in a thousand. How many servers does the stream leave behind now? Would you give up the heartbeat?
2. The relays send a heartbeat every 60 seconds, and patience is 150. Predict the last server and the messages per second.
3. In the third part, give the flags 50% instead of 5% (`< 5000`). How many customers have none now, for both hashes? Explain the first number.

## Exercises

1. **Debugging.** A feature has been off for two hours. Three customers still see it, sometimes. Name four possible reasons, and the first thing you'd look at for each.
2. **Calculation.** 60,000 servers, 3,000 flags of 500 bytes, and 200 changes per day. How much is sent per day if every change sends (a) the whole list, (b) only the flag? And what if all servers are restarted once a day?
3. **Design.** Write down the rules for an *emergency* flag that has to be switched **on**, for example a stricter limit during an attack. Which of the steps do you leave out, and who's allowed to do it?
4. **Decision.** For each: flag, setting in a file, or a row in the database? (a) The new search is on. (b) Timeout to the payment provider. (c) Customer X may use the beta. (d) VAT rate. (e) Maintenance page.

## Common misconceptions

- **"Flags make deployments safe."** They move the danger to a moment when nobody is looking. That's an advantage only if the switch has its own steps and alerts.
- **"The stream is open, so everybody is up to date."** Open on one side. Ask for the version.
- **"We'll clean up later."** Later has no date.
- **"5% is a small risk."** If it's always the same 5%, then for them it's 100%.

## Interview perspective

Most candidates describe the tree and the stream. Good ones say in the first minutes that on and off are two different problems. Very good ones ask how you'd *know* that a flag has arrived everywhere. If you're asked about consistency, don't talk about CAP. Talk about the request that passes four services and sees both states, and decide once at the entrance.

A popular follow-up: "What happens if your service is down for an hour?" The best answer is short: "Nobody can change flags. Nothing else happens." Then explain how you've made sure of it.

## Solution to the prediction

(a) **About 600**, in our run 619. Every one of them believes that it's connected. (b) **95% have none, and 5% have all 20.** The hash of the customer alone is the same number for every flag, so it's always the same 5,000. With the name of the flag in the hash, 36% have none, 0.22% have five or more, and nobody has more than seven.

## Summary

- Off has to be fast, and on has to be slow. Design them separately.
- A stream needs a heartbeat, a second way, and servers that report their version.
- Decide once per request, at the entrance, and pass it on.
- Put the name of the flag into the hash, and never the percentage.
- Each flag has an owner and a date on which it's deleted. Its name dies with it.

## Further reading

- Chunqiang Tang and others, [*Holistic Configuration Management at Facebook*](https://research.facebook.com/file/877841159827226/holistic-configuration-management-at-facebook.pdf) (type: paper, SOSP 2015). The parts about Zeus and Gatekeeper are this chapter at full size, and the statistics near the end show what goes wrong with configuration, and how often.
- Pete Hodgson, [*Feature Toggles*](https://martinfowler.com/articles/feature-toggles.html) (type: article). The kinds of flags, how long each one should live, and how to keep them out of the rest of the code.
- Jayanth Varma, [*SEC order explains Knight Capital systems failure*](https://www.jrvarma.in/blog/Y2013/Knight-Capital.html) (type: summary with quotes). Two pages. Count how many small decisions had to come together.
