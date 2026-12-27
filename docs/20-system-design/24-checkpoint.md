---
title: "Checkpoint: a whole country at eight o'clock, and 27 million price labels"
sidebar_label: Checkpoint
description: "Attempt-first review of Module 20: judge eight statements, design the exam results of a country at three sizes in 45 minutes, find ten flaws in a system that opens doors, design prices that change on a shelf and at the register, move an old system that's used for one hour per year, and calculate five limits."
---

# Checkpoint: a whole country at eight o'clock, and 27 million price labels

Set aside three hours, or two evenings. Part A is about single statements. Parts B and D are complete designs, each against the clock. In Part C, you take a finished design apart, Part E is a move without a second attempt, and Part F consists of calculations.

:::warning[Attempt first]
For Parts B and D, set a timer to 45 minutes and fill in a [design sheet](./01-the-design-method.md#the-design-sheet) by hand. When it rings, you stop, even in the middle of a sentence. What's missing then is a result, too. In Part C, write down for each flaw *who's standing in front of which door*. "Not scalable" isn't an answer.
:::

All systems here are constructed. The numbers in the solution to Part B are measured: `eightlab` plays the morning. Don't open it before you've solved the part.

## Part A: eight statements (20 minutes)

For each: right or wrong, and what's the *one* sentence that explains it?

1. "We send the campaign to 5,000 people first. If nobody complains within half an hour, the text is right."
2. "Our hotel only counts how many rooms are sold for each night. We can still promise every guest *one* room for their whole stay."
3. "Every message carries the server's time in microseconds. So all phones show the right order."
4. "If the service for feature flags is gone for a whole day, our customers notice nothing."
5. "Every night, we compare our payments with the provider's list. So we can do without an idempotency key."
6. "With *least time left first*, we need 5 machines for the night instead of 74. And if one of them fails, this rule is also the best one for the rest of the night."
7. "The lock service guarantees that only one process has the lock. So only one process writes."
8. "We have 700 searches per day. An index is worth it from 5,000 on, but our numbers may be wrong by a factor of two. So we should measure exactly before we decide."

<details>
<summary>Solution to Part A</summary>

1. **Wrong.** If 6% read it and one in 500 of those writes to you, 5,000 people are not even one letter. The step is only a test if a mistake would show ([Chapter 16](./16-notifications.md#a-campaign-is-a-deployment)).
2. **Right.** Give out the rooms in the order of arrival. If no night is sold too often, there's always one free that stays free for them ([Chapter 19](./19-booking.md#a-room-not-this-room)).
3. **Wrong.** They all show the *same* order. In 30% of the conversations, two messages of one person are swapped in it, because the first one had to be sent again ([Chapter 18](./18-chat.md#four-ways-to-put-messages-in-order)).
4. **Right**, if it's built as in [Chapter 6](./06-feature-flags.md#the-architecture): every server has all flags in memory and on disk. The price: for this day, nobody can switch anything *off* either.
5. **Wrong.** The comparison finds double payments. But then, the people have already paid twice. One prevents, the other one finds. You need both ([Chapter 20](./20-payments.md)).
6. **The first half is right, the second one is wrong.** With four machines, the rule goes from 0 to 2,839 late jobs. Then only one thing helps: deciding what may be late ([Chapter 17](./17-job-scheduler.md#the-night-with-one-machine-too-few)).
7. **Wrong.** A process can stand still, lose the lock and then write. Whoever is written to has to check a number that only grows ([Chapter 8](./08-lock-service.md), [Module 13](../13-consensus-and-coordination/10-locks-and-leases.md)).
8. **Wrong.** You're seven times below. Even if both numbers are off by a factor of two, the answer stays the same. Decide, and write down the number at which you look again ([Chapter 22](./22-decision-catalog.md#most-decisions-are-easy)).

</details>

## Part B: eight o'clock (45 minutes, timed)

Once a year, on one day at 8:00, everybody learns the results of their final exam. A result is a page with points and a text of about 1 KB. The offices deliver all of them by 17:00 on the day before. Nobody may see one earlier, and everybody may only see their own. In the weeks afterwards, 1% are corrected.

Design it for **200** pupils of one school, for **800,000** in one country, and for **12 million**. For each step from one size to the next: what's full first, and what do you change?

<details>
<summary>Hint, after 15 minutes at the earliest</summary>

When do you know the answer to every request of the morning? And what exactly is secret at 8:01?

</details>

<details>
<summary>Solution to Part B</summary>

**The hard part:** everything has been known since the evening before, and all the load comes in one minute, once a year, without a rehearsal.

**200 pupils: envelopes,** in the hall of the school. That's not a joke. It's personal, it works without a network, and there's somebody to talk to. If it has to be online, one small server and one table are enough. Whoever draws a queue here has lost the point.

**800,000 pupils.** 20% are waiting with their finger on "reload", so 165,000 requests come in the first second. A page with a login costs about 2 ms of CPU time, so 16 processors make 8,000 per second. Many people now write "autoscaling". But that needs minutes, and the peak lasts one. `eightlab` plays it, with people who reload after eight seconds:

| | Per second | 1 min | 5 min | 30 min |
|---|---:|---:|---:|---:|
| One server | 8,000 | 8% | 8% | **8%** |
| **One server that says "later" if it's full** | 8,000 | 52% | 93% | **100%** |
| Ten servers | 80,000 | 52% | 93% | 100% |

*(After one minute, 52% have come at all, so that's everybody.)*

The first line never recovers. After eight seconds, all answers go to people who've already reloaded: 14 million pages for nobody ([Module 10](../10-scalability/11-metastable-failures.md)). The same machine, with one honest sentence, does it. So for this size, a page for each pupil is a **good** solution, if it's calculated the evening before, and if the server refuses early.

**12 million pupils.** Ten servers that don't say "later" get stuck at 5%. If they do, everybody has a result after some minutes. It works, but all personal data is online at the worst moment, behind a login that can break. There's a more elegant way: **separate what's personal from what's urgent.**

```text
weeks before   each pupil gets a code on paper, 16 random characters
evening        file = result, encrypted with code + key of the day
               its name is a hash of the code
6:30 - 8:00    each app loads its file, at a random moment
8:00           the key of the day: 32 bytes, the same for everybody
```

The personal part travels slowly: 148 files per second for 800,000 pupils, 2,200 for 12 million. The urgent part is public and the same for all. So a content delivery network can give out both, because it doesn't know any secret. Encrypting all 800,000 takes the laptop 1.8 seconds. There's no database and no login at 8:00.

And if the network of the provider is gone? One server of our own gives out the key 17,000 times per second. That's less than you'd think: 0.9 ms of CPU time each, ten times as much as a lookup in a database. Over a connection that's already open, it would be 0.05 ms. The rest is the greeting. So this server has to say "later", too. Without that, the clever design also gets stuck at 1%.

**Five failures.**
1. *The key isn't there at 8:00.* Two people in two places can publish it. At 7:30, a test key opens a test file.
2. *A result is wrong.* At 8:00, there's no way back. So on the evening before: number of pupils and average for each school, against the list of the office. 50 files opened by hand.
3. *Somebody hasn't loaded their file.* Then they load it at 8:00. 3% are 24,000 files.
4. *The key leaks at 22:00.* Then pupils can open *their own* result early. Annoying, and no catastrophe. Compare that with a leaked database.
5. *Somebody lost their paper.* The school has the envelope. The first size is the fallback for the others.

**Corrections:** 8,000 in the weeks afterwards, so there's no hurry any more. A corrected result is a new version, and not a changed page: "Corrected on July 3, biology 11 instead of 9 points." The old one stays visible, because somebody may have applied for a place with it.

**Attackers:** 16 characters out of 32 are 2⁸⁰ possibilities. Name and birthday as a login would be a gift to every classmate. Fake pages ("see it tonight!") will exist, so the address is printed on the paper.

**Two points each:** the hard part in one sentence · paper or one server for 200 · a calculation for the first second · "later" instead of more machines, or a reason why nobody has to wait · calculated the evening before · what happens before 8:00 so that nothing's wrong after it · corrections as a new version. **Solid from 8, strong from 11 of 14.** The key of the day is worth no extra points. It's one of several good answers.

</details>

## Part C: ten people in front of a door (30 minutes)

This is on the wiki of a startup:

> **Flatkey** lets guests into 60,000 holiday flats without a key. 2 million stays per year, in twelve countries.
>
> Each booking gets the next number, for example 2,104,417. The door code is its last six digits. A job sends the codes of the day by SMS, every day at 13:00 UTC.
>
> The lock has a mobile connection. For each code, it asks our service, which looks into the booking: is it this flat, and has the stay begun? Each attempt goes into the log, together with the code, so that support can help.
>
> When the door opens for the first time, the stay has begun, and we take the money. If the payment provider doesn't answer within five seconds, we try again, up to three times.
>
> Four websites sell the flats. Each gets our calendar every 15 minutes, and we accept what they've sold.
>
> When the guests leave, they press "I've left" in the app. Then the code ends, and the cleaners come.
>
> New software goes out to all locks on Tuesday evenings, when few people arrive.
>
> The service runs in three zones. That's why we promise 99.99%.

1. Find ten flaws. For each: what happens to whom, and the smallest repair.
2. Which three do you repair first, and why these?
3. One sentence in the text is a good idea. Which one?

<details>
<summary>Solution to Part C</summary>

| | Flaw | What happens | Smallest repair |
|---:|---|---|---|
| 1 | The code comes from a number that counts up | whoever books knows thousands of codes that are valid now or soon, and only has to find the doors | a random code for this lock and this stay, and a pause after five wrong ones ([Ch. 3](./03-url-shortener.md)) |
| 2 | The lock asks the service each time | no network, or our outage: families stand in the rain | the lock knows the codes of the next days by itself ([Ch. 6](./06-feature-flags.md)) |
| 3 | One job for twelve countries, at one moment | in some countries, the code comes in the middle of the night, or after the arrival. If the job doesn't run, nobody notices | one expected message for each stay, by local time, and an alarm for what's missing ([Ch. 17](./17-job-scheduler.md)) |
| 4 | Codes in the log | everybody in support can open 60,000 flats | log the number of the booking, not the code |
| 5 | Payments repeated without a key | some people pay two or three times | our own number, the same for each attempt ([Ch. 20](./20-payments.md)) |
| 6 | The money is taken *after* the door is open | "declined", and the guest is in the bedroom | reserve the amount before the code is sent |
| 7 | Calendars that are 15 minutes old, and everything is accepted | two families, one flat | it's *this* flat, so no overbooking helps. The sale asks us, and the database forbids overlaps ([Ch. 19](./19-booking.md)) |
| 8 | The code ends when somebody presses a button | whoever forgets it can come back in August | the code ends with the stay, always. The button only ends it earlier: a lease ([Ch. 8](./08-lock-service.md)) |
| 9 | All locks get new software at once | a bug closes 60,000 doors | 50 empty flats first, then 1,000, and only then the others ([Ch. 21](./21-api-gateway.md)) |
| 10 | 99.99% for the *service* | the guest needs lock, battery, network and SMS. The promise is about something else | measure "door opened within ten seconds of the first try" ([Module 17](../17-reliability/01-what-do-you-promise.md)) |

**The order.** *First number 1:* people are asleep behind these doors, nobody would notice an attack, and random codes for new bookings are a day of work. *Then number 5,* because it's one line. *Then number 2,* because it's the largest one: it takes months, so it has to begin now. Until then, there's a phone number that's answered at night, and a second code that the lock knows by itself.

Another order can be just as good, if it has a reason with *damage* and *effort* in it. "Alphabetical" and "the easy ones first" aren't reasons.

**The good idea:** new software on Tuesday evening, when few people arrive. Somebody has thought about who's standing at the door. The same thought is missing in the rest of the text.

**Solid from six flaws with a person in each, strong from eight.**

</details>

## Part D: the price on the shelf (45 minutes, timed)

A supermarket chain has 900 shops. In each one, 30,000 small electronic labels show the prices on the shelves. They get their text by radio from a station in the shop, about ten labels per second. They need power only for a *change*. With an empty battery, a label goes on showing the last price. Prices are made at the headquarters. Customers put something into their cart and reach the register 5 to 60 minutes later. By law, they pay at most what the shelf says. Now and then, a shop has no connection for days.

Design it for **one shop** with 300 new prices per week, for **900 shops** with 2,000 new prices per shop every night (closed from 22:00 to 6:00), and for the **same 900 shops, open day and night, in which 2,000 articles, such as bread and fruit, get a new price every hour.**

<details>
<summary>Hint, after 15 minutes at the earliest</summary>

The shelf and the register will differ for a while. In which direction does it hurt?

</details>

<details>
<summary>Solution to Part D</summary>

**The hard part:** the shelf and the register can't change at the same moment, and the customer looked at the shelf up to an hour ago.

"Both change at 3:00" doesn't work. 2,000 labels take more than three minutes, all 30,000 take 50, and some never answer. No transaction can include a battery.

But only one direction hurts: the register wants *more* than the shelf says. So:

- **The price goes down:** first the register, then the label. In between, people pay less than expected.
- **The price goes up:** first the label. It confirms. After an hour, when everybody who saw the old price has left, the register follows.

For the register, that's a single rule: **the lowest price that this label may have shown during the last hour.** If a label hasn't confirmed, the old price still counts. So a broken label costs a few cents, and not a court case. And it's on the list: 2,000 changes expected, 1,997 confirmed, three for a person with a ladder.

**One shop:** 300 prices per week, one program, one table. The shop is closed at night, so the hour takes care of itself. Paper labels and a person for two hours might still be the better system. Say so.

**900 shops:** 1.8 million changes per night are 500 per second for an hour. One PostgreSQL at the headquarters does that. Every shop has a small server with its own 30,000 prices, 3 MB, *and those of the coming days:* "valid from Monday, 6:00" arrives on Thursday. So the shop works for days without a connection. It asks for "everything after no. 88,123", like a phone in the [chat](./18-chat.md#a-push-is-a-hint).

**Every hour, day and night.** Here's the trap. 500 changes per second all day are no problem. The radio needs 200 of 3,600 seconds. All machines say yes. But the register takes the lowest price of the last hour, and for the bread, that's always one of the last two or three prices: **an increase hardly ever counts.** The design is full, and what's full is the time that a person needs for shopping.

So the answer isn't technical: prices go *down* at any time, and *up* once a day, at four in the morning, when the shop is nearly empty. A price has to live much longer than a visit. Whoever wants something else needs another way to know what a customer has seen: a cart that scans when something is put in, for example.

**Five failures.**
1. *€1.99 becomes €0.19.* A change by more than half needs a second person, and new prices go to five shops a night earlier. The correction is an *increase*, so it takes an hour. Until then, the staff takes the item off the shelf.
2. *An empty battery* shows the old price forever. No confirmation, so it's on the list, and the register charges the old one.
3. *No connection:* the shop goes on with what it has. The headquarters sees the last number of each shop.
4. *The server of the shop dies.* Each register has the 3 MB too.
5. *The label hangs at the wrong article.* Nothing electronic notices. A person walks through with a scanner, one aisle per day.

**Two points each:** the hard part · the direction that hurts · a rule for the register that needs no simultaneous change · labels confirm, and what's missing is a list · prices are in the shop, also those of the future · at the third size, *what's* full, and a decision that isn't technical · a wrong price before and after it's sent. **Solid from 8, strong from 11 of 14.** Whoever has connected 27 million labels to the cloud loses the points for the shop.

</details>

## Part E: a move without a second attempt (20 minutes)

You've designed the results for 800,000 pupils. But there's an old system: one server and a database. It calculates each page when somebody asks for it, and the login is name, birthday and school. In both of the last years, it was down for two hours from 8:00 on. The next day of results is in **ten weeks**, and there's exactly one per year.

Write the plan: which steps, when, how you'd notice that something's wrong, and how you'd get back. From which moment on is there no way back?

<details>
<summary>Solution to Part E</summary>

The usual tools, "1% of the users first" and "watch it for a week", don't exist here. There's one hour per year. So you have to **create the traffic yourself, and move all the checking in front of 8:00.**

| When | Step | How do you notice a mistake? | Way back |
|---|---|---|---|
| Weeks 1–3 | The new program makes files from *last year's* data | compare every page with the old program's: 0 differences, or an explanation for each | nothing has changed yet |
| Weeks 2–4 | Codes go to the schools, on paper | five schools first. Are there two with the same code? | the old login still works |
| Week 5 | Load from outside: 165,000 requests in one second, for the files and for the key | does "later" work? Is the rate as calculated? | – |
| **Week 7** | **A rehearsal, on a Wednesday at 8:00.** Everybody gets a real file: "This is a test. Your result comes on June 24" | how many have opened it, on which phones, with which errors | – |
| Week 8 | Repair, and a second rehearsal with 20 schools | the errors of the first one are gone | – |
| Week 9 | Nobody changes anything any more | | |
| Evening before | *Both* programs calculate. Compare all 800,000, and the averages of each school | 0 differences | use the old system |
| 7:30 | Test key, test file, on ten phones | it opens | the key isn't out yet: the old system |
| **8:00** | **The key** | | **none** |

**The way back ends at 8:00,** and not a minute earlier. Up to then, the key can be held back, and the old system can be opened instead. After that, 800,000 people have seen something, and nobody can make them forget it.

The old system isn't thrown away. It's put behind the honest sentence "later", and opens at 8:30 for everybody who has lost their code. The year after, it goes.

**Strong:** the comparison of both programs with old data; a rehearsal with real people; the moment without a way back, named. **Weak:** a parallel system with half of the pupils. That tells you which half was unlucky.

</details>

## Part F: five numbers (20 minutes)

1. 25 machines with 8 slots each, a night of 7 hours, 1,100 hours of work. One night is lost. How many nights until everything is as before? How many more machines would do it in two nights?
2. 4% open a message, and one in 1,000 of those would write to you if something's wrong. You want three letters. How large is the first step?
3. Your service has 3,000 requests per second to spare. 5% open the app, and each sends 8 requests. How fast may a campaign to 2 million phones be, and how long does it take?
4. A chat with 2 million people online. 200 contacts each, 40% of them online, everybody comes and goes six times per hour. How many "is online" messages are that per second, if you send them to everybody? How many messages do people write, at half a message per minute, each to two phones?
5. An index costs $9,000 more per month, and a search without it $0.05. You have 700 searches per day. What's the number, how far away are you, and what do you write into the record?

<details>
<summary>Solution to Part F</summary>

1. 25 × 8 × 7 = 1,400 hours, so the night is 79% full. 0.79 / 0.21 = 3.7, so **four nights**. For two nights, you need room for three nights of work in two: 1,650 hours per night, 29.5 machines. **Five more.**
2. 3 / (0.04 × 0.001) = **75,000**. With exactly that, you get at least three letters in only 58% of the cases. Take **300,000**.
3. 3,000 / (0.05 × 8) = **7,500 per second**, so four and a half minutes. The provider's limit may be higher. It doesn't matter.
4. 2 million × 6 / 3,600 × 200 × 0.4 = **267,000 per second**. Messages: 2 million × 0.5 / 60 × 2 = **33,000**. The green dots cost eight times as much as the chat. If a phone only asks about those on its screen, they nearly disappear.
5. $9,000 / 30 / $0.05 = **6,000 searches per day**. You're 8.6 times below, and even if both prices are wrong by a factor of two, it's clear. "We read through the files. 700 searches per day, and an index is worth it from 6,000 on. Look again at 3,000."

**Solid from three, strong with all five** and the 58% in the second one.

</details>

## Rubric

Compare your written answers, not what you remember thinking.

| Part | Solid | Strong |
|---|---|---|
| A | six of eight, with the reason | 2 and 4 recognized as right, and both halves of 6 |
| B | 8 of 14, and stopped after 45 minutes | envelopes for 200, and "later" before any second server |
| C | six flaws, with a person in each | eight, and an order with damage *and* effort |
| D | 8 of 14 | what's full at the third size is a person, not a machine |
| E | the moment without a way back | a rehearsal with real people, and a comparison with old data |
| F | three of five | says how certain the first step is |

**Ready to go on:** solid in all parts, and strong in B or D. If the time was the problem and not the ideas, do three problems from [`drill`](./23-interview-perspective.md) with the timer, and look at *when* you said the hard part. If C was hard, take one of your own designs, and write a person in front of every arrow.

## After the checkpoint

Record your results and weak areas in the [knowledge map](../00-orientation/08-knowledge-map.md). Then collect your designs from this module: choose ten, and correct each in 15 minutes with what you know now. They're the portfolio that [milestone 6](../00-orientation/04-milestones.md) asks for. Leave the mistakes of the first version in, crossed out. They show more than a clean copy.

You can now draw a system, defend it, and say when it stops working. What's missing is the day on which it's installed, and the night after. [Module 21](../21-production-engineering/index.md) is about that: how software gets into production, how you notice that it's a bad idea, and how you get it back out.
