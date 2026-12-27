---
title: "Both phones showed the same four messages, and one of them meant yes"
sidebar_label: "Case study: chat"
description: "20,000 conversations on phones with a bad network, and four ways to put the messages in order. Three of them lose something or turn answers around. Why a push is only a hint, why messages are 6% of what a chat sends, and how one number does three jobs."
---

# Both phones showed the same four messages, and one of them meant yes

*This story is constructed. The numbers are measured below.*

Mira is moving a database and asks Jon two questions in the chat. Jon answers both and walks into a lift, and the phone loses its connection for four seconds. Afterwards, the two phones show this:

```text
Jon's phone                         Mira's phone
Mira: Is the copy complete?         Mira: Is the copy complete?
Mira: Can I delete the old one?     Mira: Can I delete the old one?
Jon:  Yes.                          Jon:  Not before tomorrow!
Jon:  Not before tomorrow!          Jon:  Yes.
```

"Yes." got lost in the lift, and Jon's phone sent it again a little later. No message is missing, and none is there twice. Every dashboard says "100% delivered". Mira reads the last two lines, and deletes the database.

:::note[Attempt first]
Take 45 minutes and an empty [design sheet](./01-the-design-method.md#the-design-sheet). Design a chat: 40 million people per day, 10 million of them online at the peak, 3 billion messages per day. Groups have up to 200 members, and some communities have 100,000. People use a phone and a laptop, and they go through tunnels. Pictures are in the [file store](./14-object-storage.md), and whoever isn't online gets a [notification](./16-notifications.md). So here, it's only about the messages.

Predict as well: (a) If a phone shows messages in the order in which they come in, in how many conversations do two phones end up with a different order: 2%, 20% or 90%? Is it enough to sort them by the clock of the server? (b) Which share of all packets that your servers send are messages?
:::

## The hard part

*Everybody has to see the same order, and a phone has to notice by itself that something is missing.*

The server can't notice it. For the server, a message that was sent to a phone in a lift looks like any other.

## Four ways to put messages in order

`chatlab` plays 20,000 conversations. The phones are disconnected for 15 seconds every three minutes, and 0.3% of the messages from the server disappear without an error:

| Sorted by | Never appear, per 10,000 | Two phones differ | Two messages of one person are swapped | An answer is above its question |
|---|---:|---:|---:|---:|
| Order in which they come in | 20 | **88%** | 42% | 27% |
| Clock of the sender's phone | 46 | 0% | 0% | **33%** |
| Clock of the server | 20 | 0% | **30%** | 0% |
| **Number from the server** | **0** | **0%** | **0%** | **0%** |

*(Share of conversations with 40 turns in which it happens at least once.)*

The third line is the popular one, and it's the one from the story. All phones agree. They agree on the wrong order, because "Yes." reached the server after "Not before tomorrow!".

**The last line needs three rules, and not only a number.**

1. *The server counts.* Each conversation has a last number. A new message takes the next one, in the same transaction in which it's stored. There's no gap and no number twice.
2. *The sender waits.* A phone sends its second message only when the first one has got its number. Leave this rule out, and messages are swapped in 31% of the conversations again, with perfect numbers.
3. *The receiver looks for gaps.* After 4,710 comes 4,711. If a phone gets 4,712, it doesn't show it yet. It asks for what's missing.

## A push is a hint

Many designs treat the open connection as the way on which messages travel. But a connection only knows that a phone was there a moment ago. So we turn it around: **the list in the database is the chat. The push only says that it has got longer.**

```text
phone  -> server   conversation 88, my message no. 17: "Yes."
server -> phone    no. 17 is stored as 4,711
server -> others   conversation 88, 4,711: "Yes."

phone  -> server   conversation 88, everything after 4,709 please
```

The last line is the most important request of the app. After a tunnel: everything after 4,709. After a gap: the same. On a new laptop: everything after 0, the newest first. When the app opens after a week: the same. There's one way for all cases, and it's used so often that it works.

If the push of the *last* message is lost, no later one shows the gap. So the sign of life, once a minute, carries the newest number of the conversation that's on the screen.

And no. 17? That's the phone's own counter. If the answer "stored as 4,711" gets lost, the phone sends no. 17 again. The server knows it already, and gives the same answer. That's all there is to "exactly once" ([Module 11](../11-distributed-foundations/05-delivery-semantics.md)).

**The number has a second job and a third one.** "Has been read" isn't a receipt for each message. It's *read up to 4,709*, one number per person and conversation. And unread is 4,711 − 4,709 = 2, a subtraction. No counters that have to be right.

## The green dots cost more than the chat

10 million people are online. How many packets leave our servers every second?

| Thousand per second | To everybody | Only what's on a screen |
|---|---:|---:|
| Messages | 167 | 167 |
| "Has arrived", "has been read" | 333 | 67 |
| "Is typing" | 500 | 200 |
| **"Is online", "is away"** | **1,667** | **13** |
| Signs of life | 167 | 167 |
| Together | 2,833 | 613 |
| **Messages in it** | **6%** | 27% |

*(Our assumptions: 150 contacts each, everybody comes and goes ten times per hour, and one looks at the list of contacts 15% of the time.)*

If you optimize the messages, you optimize 6%. The most expensive feature is a green dot that hardly anybody sees at that moment. So a phone asks only about the people who are on its screen. Slack does [exactly that](https://slack.engineering/real-time-messaging/).

These four small signals also need less care. "Is typing" is never stored, never repeated, and it's the first thing that's thrown away if a phone is slow. Sort what you send into *must arrive* and *may get lost*, and never put both into the same queue.

## Groups, and communities with 100,000 people

A group with 200 members needs one row and up to 200 pushes. That's fine.

In a community, the work grows with the square of its size. [Discord calculates](https://discord.com/blog/maxjourney-pushing-discords-limits-with-a-million-plus-online-users-in-a-single-server): if 1,000 people say one sentence each, there are a million deliveries. With 100,000 people, there are ten billion. Their first big step was to look at who's really watching: about 90% of the connections in large communities were passive. These don't get the messages. They get a hint that there are some.

That's our rule again: *push only to those who have it on their screen, and all others ask when they look.* The row exists once, however many members there are.

## The architecture

```mermaid
flowchart LR
  P["Phones"] <--> C["Connection<br/>servers"]
  C -->|"no. 17"| S["Chat service:<br/>number, store"]
  S --> D[("Messages:<br/>64 parts")]
  S -->|"4,711"| C
  S -->|"offline"| N["Notifications"]
```

**The chat service** stores and gives the number. `UPDATE conversation SET last = last + 1 ... RETURNING last` and the `INSERT` are one transaction. The lock is on one conversation, so conversations never wait for each other. At the peak, 83,000 messages come in per second. Divided by conversation into 64 parts, that's 1,300 [commits per second](./02-building-blocks.md#the-column-to-take-with-you) for each.

**The store.** 3 billion messages of 200 bytes are 600 GB per day. In nearly all cases, people read the newest ones. So a part keeps 30 days in PostgreSQL, about 280 GB. Older messages are packed in blocks of 1,000 and go to the file store, as the [log lines](./12-log-aggregation.md) did.

**The connection servers** know which phones are here, and nothing else. In Go, an idle connection took [2.3 KB](../02-operating-systems/05-sockets-from-the-kernel-side.md) on my machine, plus a few in the kernel. With encryption and buffers, it's several times that. So one server could easily hold a million. We take 100 servers with 100,000 each, for another reason: when one dies, all its phones come back at once, and that has to be bearable.

Who's connected where? That's a small table in memory: person, connection server, valid for 90 seconds. If it's wrong, a push goes nowhere, and the phone notices the gap. That's why it may be wrong.

| Rejected | Because | What would change our mind |
|---|---|---|
| The time as the order | 30% of conversations with swapped messages | nothing |
| A copy of each message for every member | 100,000 copies in a community | only small groups, or messages that the server can't read: then each device has its own encrypted copy |
| A log with one partition for each conversation | hundreds of millions of partitions | a few thousand rooms |
| Ordering on the phones, without a server | [possible](../11-distributed-foundations/04-logical-time.md), but we have a server | phones that talk to each other directly |

**Promises.** One tick means: stored on two machines. All phones show the same order. If both are online, a message is there within half a second, in 99% of the cases. The green dot may be a minute old.

**Five failures.**

1. *A connection server dies.* 100,000 phones wait for a random time of up to 20 seconds, connect to another one, and ask for everything after their last number.
2. *A tunnel for millions:* a mobile network is gone for ten minutes. Then "everything after" is limited: the newest 50 of the conversation on the screen, and for the others only the number.
3. *A database part switches to its copy.* If the copy is a little behind, it gives 4,711 a **second time**, to another message. Phones that have the first one will never ask. So here, a commit waits for the second machine ([Module 12](../12-replication-and-consistency/02-topologies-and-failover.md)).
4. *The service that gives numbers is slow.* The phone shows its own message at once, in gray. It gets its place when it gets its number.
5. *One message makes the app crash.* The phone starts again, asks for the same message, and crashes. So the app remembers at which number it crashed, and leaves that one out.

**Attackers.** Somebody was removed from the group, and their connection is still open. So the check "is a member" happens for each message and each question, and not only when a connection begins. A new member may ask for everything after 0. Decide whether they may see what was written before their time.

**What we watch.** How many gaps the phones find, per 10,000 messages. Only they can see it. The time from "stored" to "shown" on real test phones. The number of phones that connect again per second.

## Ten times, a hundred times

At **10×**, 100 million people are online, on several continents. The number of a conversation has one home, so for some, "stored" takes 150 ms longer. They won't notice, since their own message is shown at once. Move the home of a conversation to where most of its members are.

At **100×**, the plan would be the same, with more parts. The question would be who pays for it: with 27% messages, you'd look at the signs of life next.

At **a hundredth**, 100,000 people are online and write 830 messages per second. Two processes and one PostgreSQL are enough. But the three rules and "everything after" are needed on the first day. An order can't be repaired afterwards: nobody knows any more in which order Jon wrote.

## What breaks this design?

- **Changes to old messages.** Somebody corrects 4,690, and all phones have already passed it. "Everything after 4,711" doesn't contain it. So a correction, a deletion or a reaction is a *new entry* with a number of its own that points to 4,690.
- **"Happy New Year" in a community.** 50,000 messages for one row, and one commit takes [184 µs](./02-building-blocks.md). Give the numbers in groups: one transaction for 100 messages.
- **The order between two conversations.** "Look into the other group" may arrive before the thing that it's talking about. We don't promise anything there. Say so.
- **The app that does everything when it opens.** It asks for 300 conversations at once. Load the list, and the rest when somebody scrolls.

## Experiment

```bash
cd projects/labs
go run ./20-system-design/chatlab     # 6 s
```

1. Set `lost` to 0: every message to a connected phone now arrives. Predict which three columns stay as they are.
2. Take the rule away from the sender: replace `len(waiting[e.phone]) > 1` with `false`, and `len(q) > 1` as well. What happens to the last line?
3. The app now closes its connection as soon as it's in the background, so people come and go 60 times per hour (`switches`). What's the share of messages in the first column?

## Exercises

1. **Calculation.** A phone was off for a week. It has 300 conversations, 60 of them with news, 2,000 messages of 200 bytes. A request takes 80 ms. Compare one request per conversation, one for all, and "first the list, then the screen". What does the person see after half a second?
2. **Decision.** Does it get a number, is it stored, and may it be lost: (a) a thumbs up, (b) "is typing", (c) "deleted for everyone", (d) "read up to 4,711", (e) a picture that's still being uploaded?
3. **Debugging.** Since the last version, some people see new messages only after they've closed and opened the app. The server's logs show that everything was pushed. Which number would tell you at once which half is wrong?
4. **Design.** A second device: the laptop was off for a month, and in the meantime, the phone has written, read, corrected and deleted. What does the laptop ask, and in which order does it show things?

## Common misconceptions

- **"WebSockets deliver reliably."** They deliver to the phone's operating system, if the phone is still there. Nobody tells you if it isn't.
- **"The timestamp gives the order."** It gives *an* order. In 30% of the conversations, it's the wrong one.
- **"A chat is hard because of the billions of messages."** Those are 6% of the packets, and 1,300 commits per second and part.
- **"We need exactly-once delivery."** You need a counter on the phone and one on the server.

## Interview perspective

"Design WhatsApp" is asked everywhere, and most answers begin with connections and a big database. Begin with the two phones: "What must be the same on both, and how does a phone find out that something's missing?" The number per conversation answers both, and it gives you read marks and unread counts for free. Then calculate what's sent, and point out that presence is ten times as much as the messages. If you're asked about large groups, say that the work grows with the square, and that you only push to those who are looking.

## Solution to the prediction

(a) **88%**. In a conversation with 40 turns, two phones nearly always differ somewhere. The clock of the server makes them equal, but in **30%** of the conversations, two messages of the same person are swapped. (b) **6%.** More than half is "is online" and "is away".

## Summary

- The server gives each message the next number of its conversation. The sender waits for it, and the receiver looks for gaps.
- The list is the truth, and the push is a hint. "Everything after 4,709" is one request for all cases.
- One number per person and conversation replaces receipts and counters.
- Send only what's on a screen. Presence costs ten times as much as messages.
- In communities, there's one row for all, and only those who are looking get a push.

## Further reading

- Slack, [*Real-time Messaging*](https://slack.engineering/real-time-messaging/), 2023 (type: engineering blog). The way of a message through their servers, and which events are never stored.
- Discord, [*Maxjourney: Pushing Discord's Limits with a Million+ Online Users in a Single Server*](https://discord.com/blog/maxjourney-pushing-discords-limits-with-a-million-plus-online-users-in-a-single-server), 2023 (type: engineering blog). Passive connections, relays, and why the work grows with the square.
- Facebook, [*Building Mobile-First Infrastructure for Messenger*](https://engineering.fb.com/2014/10/09/production-engineering/building-mobile-first-infrastructure-for-messenger/), 2014 (type: engineering blog). One ordered queue per person with pointers: another cut through the same problem.
