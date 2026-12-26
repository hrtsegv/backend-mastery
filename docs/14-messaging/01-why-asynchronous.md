---
title: "The mail server is down, and nobody can buy anything"
sidebar_label: Why asynchronous
description: "What a message between two services buys: independence in time, in load and in knowledge of each other. And what it costs: nobody knows any more whether something has happened. With the arithmetic for the backlog after an outage."
---

# The mail server is down, and nobody can buy anything

*This story is constructed, but every company has its own version of it.*

An order needs four steps: charge the card, reserve the goods, send a confirmation by mail, count the sale in the statistics. The order service calls the four services one after the other.

One morning, the mail service is down for ten minutes. The shop sells nothing during this time. The customers see an error. Their cards have already been charged.

The team puts a queue between the services. The next outage of the mail service lasts ten minutes again, and no customer notices. But on the following day the phone rings: "I paid three hours ago, and I still have no confirmation." On the dashboards, every service is green.

:::tip[Predict first]
50 orders arrive per second. The mail service was down for ten minutes, and the messages have been waiting in the queue. The mail service can send 55 mails per second. How long after the outage is the last customer still waiting longer than usual? Second question: in a peak, 60 orders per second arrive for an hour, but the workers only manage 50. What does the queue change about that?
:::

## Three kinds of independence

A call says: "Do this now, I'll wait." A message says: "This has happened", or "please do this at some point". The sender only waits until the broker has stored the message. This separates the two sides in three ways:

| Independent in ... | means | What the call needs instead |
|---|---|---|
| **time** | the receiver may be down or restarting | both must be available at the same moment |
| **load** | the receiver works at its own speed. A peak waits | the slowest one sets the pace for all |
| **knowledge** | the sender doesn't know who listens. A fifth service subscribes, and nothing changes in the order service | the sender knows every receiver, its address and its errors |

`asynclab` simulates the shop for an hour. All steps take 20 ms on average, and the mail service is down from minute 10 to 20:

| | p50 | p99 | Orders failed | Latest mail |
|---|---:|---:|---:|---:|
| Four calls, timeout 2 s | 84 ms | 2,090 ms | **16.8%** | – |
| Two calls and one message | 37 ms | 136 ms | **0%** | after 600 s |

The first line is the arithmetic from [Module 11](../11-distributed-foundations/10-designing-for-partial-failure.md): if an answer needs four services, it fails when one of them does. The second line leaves only those steps in the call that the customer's answer really depends on. Without a paid card there is no order. Without a mail there is.

Note that payment and stock are still calls. The question isn't "synchronous or asynchronous?" for a whole system. It is asked for each step:

> **Does the sender need the result in order to answer?** If so, it's a call. If the result only has to be there *eventually*, it's a message.

## What you give up

**You no longer know whether it has happened.** A call ends with a result or an error. A message ends with "stored". If the mail can't be sent, there is no customer left whose request could fail. The error has nobody to go to. It becomes a number on a dashboard, if somebody has built one.

**The answer is older than the question.** The customer places an order, opens "My orders", and it isn't there. Everything that [Module 12](../12-replication-and-consistency/03-lag-and-session-guarantees.md) said about replicas that lag behind applies here as well. Every consumer of events is a replica with a program in between.

**The order isn't given any more.** Two calls after each other happen after each other. Two messages can overtake each other, unless somebody takes care of it. [Chapter 6](./06-consumers.md) shows who.

**Everything can come twice.** That was [Module 11](../11-distributed-foundations/05-delivery-semantics.md). With a queue, it isn't an exception, but part of the contract.

**The stack trace is gone.** The reason for an error lies in a different process, on a different day. Without an ID that travels along through all messages, nobody can put the pieces together ([Module 15](../15-observability/05-tracing.md#through-a-queue-parent-or-link)).

And there is a new system that everything depends on: the broker. It's now the one part that must never be down.

## The backlog has to be paid back

During the outage, work piles up. Afterwards, the workers have to do the new work *and* the old. Only what they can do in addition reduces the queue:

> Time to catch up = backlog ÷ (capacity − arrivals)
>
> With an outage of length *T*: *T* × arrivals ÷ (capacity − arrivals)

Ten minutes of outage at 50 orders per second make 30,000 waiting messages. The table shows the simulation and the formula:

| Workers can do | Normal utilization | Queue empty after | Formula |
|---:|---:|---:|---:|
| 52.5 per s | 95% | **210 min** | 200 min |
| 55 per s | 91% | 96 min | 100 min |
| 62.5 per s | 80% | 40 min | 40 min |
| 75 per s | 67% | 20 min | 20 min |
| 100 per s | 50% | 10 min | 10 min |
| 200 per s | 25% | 3 min | 3 min |

Here is the customer who has been waiting for three hours. The outage lasted ten minutes. The workers were utilized to 95%, which looked efficient. So their reserve was 5%, and with 5% you pay off a debt slowly.

**A rule of thumb from this:** with a utilization of 50%, catching up takes as long as the outage. With 80%, four times as long. With 95%, nineteen to twenty times. Decide how long catching up may take, and calculate the capacity from it. In the normal case this capacity looks wasted.

During this time, new messages wait behind the old ones. That isn't always what you want: a confirmation from three hours ago may be less urgent than the one for the customer who is looking at the screen. Two ways out: a second queue for the backlog, or a deadline in the message after which nobody needs it any more. A login code that arrives after 20 minutes only causes confusion.

## A queue doesn't add capacity

If more arrives than can be done, the queue grows. It grows for as long as this is the case. 60 orders per second for an hour, workers for 50:

| Limit for the queue | Refused | Wait at the end of the hour |
|---:|---:|---:|
| none | 0% | **631 s** |
| 5,000 | 15.2% | 100 s |
| 500 | 17.2% | 10 s |
| 50 | 17.4% | 1 s |

A sixth of the work is too much, and no limit changes that. The limit only decides *who learns about it, and when*. Without a limit, nobody is refused, and everybody waits more than ten minutes at the end. With a limit of 50, those who are accepted wait for one second.

A queue helps with **peaks**: work that arrives faster for a while and slower afterwards. Against a permanent lack of capacity, it only helps to hide it. [Module 10](../10-scalability/08-backpressure-and-flow-control.md) has the details.

## Event or command?

Both are messages, but they mean different things:

| | Command: "send a mail" | Event: "an order was placed" |
|---|---|---|
| Who knows whom? | the sender knows what is to happen | the sender doesn't know what happens next |
| Receivers | exactly one | none, one, many |
| Can it be refused? | yes | no, it has already happened |
| Who defines the content? | the receiver | the sender |
| Name | imperative: `SendConfirmation` | past tense: `OrderPlaced` |

Events make services independent of each other. They also hide the process: nobody can read anywhere that a mail follows an order. The knowledge is spread over all receivers. If a process has five steps that depend on each other, a coordinator that sends commands is easier to understand ([sagas, Module 13](../13-consensus-and-coordination/09-sagas.md)).

A frequent mistake is a command dressed up as an event: `OrderPlacedPleaseSendMail`. If the sender relies on a *certain* receiver doing a *certain* thing, it's a command. Then somebody has to notice if it isn't done.

### How much belongs in the event?

- **Only the ID**: `{"order_id": 4711}`. The receiver has to ask for the rest. It needs the sender for that, and so they depend on each other in time again. And it sees the *present* state, not the one at the time of the event.
- **Everything that belongs to it**: the receiver can work alone. But every field is now a promise to people you don't know ([Chapter 12](./12-schema-evolution.md)).

**[Common practice]** Put in what the receivers need to do their work, together with an ID, a time and a version of the object. Not the complete row of your table: it would make your schema a public interface.

## When a call is better

- **The user is waiting for the result.** A queue with a reply queue behind it is a complicated call with worse error messages.
- **It's quick and seldom fails.** A message broker for two services that both have to be available anyway is one more thing that can break.
- **The order of events and the exact moment matter.** For example, checking the balance before a withdrawal.
- **The team can't operate it.** Somebody has to look at the dead letters, at three in the morning if necessary.

There is also a middle way without a broker: a table in your own database with the tasks to do. It's in the same transaction as the change, and for hundreds of tasks per second it's enough ([Module 8](../08-databases/07-locking.md#job-queues-locking-on-purpose)). You'll build exactly that in [P2.7](./14-project-job-queue.md).

## What breaks this design?

- **The broker is down.** Now the order service can't store its messages. Does it refuse orders? Does it write them somewhere else? The usual answer is the outbox ([Chapter 10](./10-outbox-and-cdc.md)).
- **"Eventually" without a number.** Nobody has decided how late a mail may be. So there is no alarm either.
- **Utilization of 95%** on the workers, because it's cheap. The next outage lasts ten minutes and is felt for three hours.
- **A chain of queues.** Five services with a queue between each. Each looks fine, and the total delay belongs to nobody.
- **The first restart after an outage.** The workers come back at full speed, and the mail server that has just recovered gets 200 mails per second. Limit the speed at which you catch up.
- **Everything through one queue.** One customer's import of 500,000 rows delays the password resets of all others.

## Experiment

```bash
cd projects/labs
go run ./14-messaging/asynclab      # 3 seconds, no server needed
```

Add a second kind of message to part 2: urgent ones, 10% of the total, in a queue of their own that the workers look at first. How long do the urgent ones wait after the outage? And how much later are the others finished? Predict both before you run it.

## Exercises

1. **Calculation.** 200 messages per second, workers for 260. The database behind them is being maintained for 25 minutes. How many messages are waiting afterwards, and for how long? How many workers do you need if it must be over after 30 minutes?
2. **Design.** A user uploads a video. It is converted, checked for forbidden content, and then published. The user wants to see the progress. Which steps are calls, which are commands, which are events? Where does the user's page get the progress from?
3. **Code review.** `if err := broker.Publish(ctx, msg); err != nil { log.Println(err) }; return ok`. What does the customer see, and what is missing? Name two better answers and their costs.
4. **Production.** Choose one synchronous call in your system that isn't needed for the answer. What would be better with a message, what would be worse, and who would notice an error?

## Common misconceptions

- **"Asynchronous is faster."** The answer is. The work as a whole takes longer, because it waits in between.
- **"The queue solves our load problem."** It solves peaks. It needs reserves to become empty again.
- **"With events, the services are independent."** In time and load, yes. In meaning they aren't: whoever changes the event changes all receivers.
- **"The message has been sent, so it's done."** It has been stored. Whether anything has happened is known only to the receiver.

## Interview perspective

"When would you use a queue here?" Don't start with a product. Say which step the answer depends on and which it doesn't. Then name the price before you're asked: nobody notices errors, results appear later, everything can come twice. What impresses is the arithmetic: the backlog after an outage of ten minutes, and how much reserve is needed to work it off. Many candidates draw a queue. Few can say how long it takes until it's empty again.

## Solution to the prediction

Ten minutes make 30,000 waiting messages, and the workers have 5 per second to spare. That's 6,000 seconds, 100 minutes (96 in the simulation).

The queue doesn't change the lack of capacity. 10 messages per second are too many, and after an hour 36,000 are waiting. At 50 per second, that is a wait of twelve minutes for the last one (631 seconds in the simulation, because arrivals and work vary). Nobody has been refused, and everybody has waited. If the peak doesn't end, it never gets better.

## Summary

A message separates two services in time, in load and in knowledge of each other. In exchange, the sender no longer knows whether something has happened, the result comes later, the order isn't given, and everything can come twice. So ask for each step whether the sender needs the result for its answer. A queue helps with peaks and outages if the workers have reserves: catching up takes the length of the outage times arrivals, divided by the spare capacity. At 95% utilization, ten minutes of outage become more than three hours. A queue never adds capacity. An event says that something has happened, a command that something should happen, and commands need somebody who notices if they fail.

## Further reading

- [Avoiding insurmountable queue backlogs](https://aws.amazon.com/builders-library/avoiding-insurmountable-queue-backlogs/) — David Yanacek, Amazon (type: engineering article). How a large operator deals with backlogs: separate queues, age as a metric, old work aside.
- [I Heart Logs](https://www.oreilly.com/library/view/i-heart-logs/9781491909379/) — Jay Kreps, 2014 (type: short book). Why events in a log connect the systems of a company better than calls from each to each.
- [What do you mean by "Event-Driven"?](https://martinfowler.com/articles/201701-event-driven.html) — Martin Fowler, 2017 (type: article). Four different things that people mean by the same word.
