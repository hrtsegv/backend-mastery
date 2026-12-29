---
title: "Nobody asked what would happen if the letter was wrong"
sidebar_label: "Design review"
description: "How to find the flaw in a design before it's built, with a method that takes an hour, a design document with six planted faults, a program that proves the two worst ones, and how to explain, defend and change a decision."
---

# Nobody asked what would happen if the letter was wrong

This story is true. The regulator's [final notice](https://www.fca.org.uk/publication/final-notices/tsb-bank-plc-2022.pdf) tells it on more than a hundred pages.

In April 2018, the British bank TSB moves its customers to a new IT platform, in one weekend. The data arrive safely. The platform doesn't work. All branches and a large part of the 5.2 million customers are affected, and it takes until December before everything is normal again. The bank pays 32.7 million pounds to customers, and later [a fine of 48.65 million](https://www.fca.org.uk/news/press-releases/tsb-fined-48m-operational-resilience-failings).

There was no lack of reviews. There were plans, tests, reports, committees and signatures. Look at three places in the notice:

- **A test that was made smaller.** The bank had two data centers that were supposed to work at the same time. About two months before the weekend, somebody decided to test this configuration only in part. That would probably have shown the error that later took away internet and mobile banking. The bank "considered the matter to be a purely technical decision". Nobody told the board which risk came with it.
- **A letter.** The IT company confirmed in writing that it was ready. The letter and those of its suppliers contained, says the notice, "to some extent forward looking statements of good intention or expectation rather than statements of fact". All but one named work that wasn't finished yet.
- **No way back.** After the weekend, a return to the old platform wasn't possible.

Each of these facts was written down somewhere *before* the weekend. What was missing was somebody who put them next to each other and asked: **if this sentence is false, what happens, and what do we do then?**

That's a design review. It's not about whether the drawing is beautiful. It looks for the sentence on which everything depends.

:::tip[Predict first]
A gift card is worth 50 euros. The balance is in PostgreSQL. In front of it, there's a cache, and every payment deletes the card's entry from it. (a) After how many steps can two shops take 40 euros each from the same card? (b) Now the database checks the balance again when it takes the money. Can the cache still show a wrong balance for an hour? (c) Which question should a manager without technical knowledge ask in a design review?
:::

## An hour for a design

Most design reviews are a presentation with questions at the end. The loudest question wins. This works better:

**Before the meeting, 30 minutes, everybody alone.** Read the document with a pen. Mark three kinds of sentences:

| Mark | Kind of sentence | For example |
|---|---|---|
| **P** | a promise | "a card can never be overdrawn" |
| **A** | an assumption | "the replica is a few milliseconds behind" |
| **W** | a word that hides work | "simply", "automatically", "is invalidated", "if needed" |

Then draw lines from each P to the A's that it needs. **A promise without a line is a wish, and an assumption with three lines is the heart of the design.** That's the one to talk about.

**In the meeting, five rounds of ten minutes:**

1. **The author says the hard part in one sentence.** If the others would have named another one, that's the most important result already.
2. **Follow one request**, with a finger on the drawing. At each arrow: what if it never arrives? What if it arrives twice, or late?
3. **Two at once.** The same request twice. Then the same thing by two different people.
4. **From today to there.** How do we get to the new system, and until when can we go back? What happens to the data that were written in between?
5. **The third month.** Who gets the alarm? What do they see? What does it cost? How does it end?

**Afterwards, one page:** what was decided, what's open (with a name and a date), and what was *rejected*, with the reason.

The fourth round is the one that's left out most often, because the drawing shows the *final* state. The way there isn't in it. In TSB's story, that was where everything went wrong.

## Review this design

Here's a document as it could land on your desk. It contains **six planted faults**. Two of them are hidden well. Take 30 minutes, with the marks and the five rounds. Then open the solution.

```text
GIFT CARDS 2.0                                    for review

1 Why. The old card system is a stored procedure in the cash
  register database of 1,200 shops. The contract ends in June.
  We need a service with an API for shops and the website.

2 Numbers. 9 million cards, 2 million with money on them.
  600,000 payments per day, 40% of them on Saturdays between
  10 and 18 o'clock. Every payment asks for the balance first,
  the website adds 3 million balance requests per day.

3 Architecture. Two instances in Go, stateless. PostgreSQL with
  one primary and one replica. Redis in front of it.

  - Balance: from Redis. If it isn't there, we read it from the
    replica, to protect the primary, and keep it for one hour.
  - Payment: the service reads the balance (see above). If it's
    enough: UPDATE cards SET balance = balance - $1 WHERE id = $2.
    Then the entry in Redis is deleted, so the cache is always
    up to date.
  - Shops send each payment with a 3 s timeout, and automatically
    repeat it up to three times.

4 Promises
  - A card can never be overdrawn.
  - Balance in less than 50 ms, payment in less than 200 ms (p99).
  - Available 99.99%: both instances run in different zones.

5 Load. 600,000 + 3 million per day = 42 requests per second. One
  small instance would be enough. We have two.

6 Migration. On Monday, May 11, at 6:00, before the shops open, we
  copy all balances (tested: 14 minutes) and switch all shops
  over. If there are problems, we switch the shops back to the old
  system at any time. It keeps running until the end of June.

7 Rejected. Event sourcing: too complex. DynamoDB: no experience.
```

<details>
<summary>Solution</summary>

**1. The money is checked in the cache (3, against the first promise in 4).** The service reads 50 from Redis, decides "enough", and the `UPDATE` takes 40 without looking. Between reading and taking, somebody else can do the same. It takes five steps (see below). The repair is one condition, and it belongs where the truth is: `… WHERE id = $2 AND balance >= $1`, and then look at how many rows were changed.

**2. The entry is deleted, and the old balance comes back (3: "always up to date").** *Hidden well.* Somebody reads the old balance from the replica, just before the payment. The payment deletes the entry. *Then* the first one writes what they've read into Redis, and it stays there for an hour. A replica that's a second behind makes that much more likely, but reading from the primary doesn't repair it.

**3. A repeated payment pays twice (3).** "Automatically repeat" after a timeout, and no number that says "this is the same payment". The first attempt was perhaps successful and only the answer got lost. Each payment needs an ID from the shop, unique in the database.

**4. The way back loses payments (6).** *Hidden well.* "We switch back at any time" sounds like safety. But what was paid in the new system during the morning, the old one doesn't know. All these cards have their old balance again and can be spent a second time. The sentence is true for the *program* and false for the *data*.

**5. The load is an average (5).** 40% of the payments in 8 of the 168 hours of a week: `600,000 × 7 × 0.4 / 28,800 = 58` payments per second, on Saturday, every Saturday. Each with a balance request. The Saturday before Christmas is higher still. It's still not much, so the *result* holds, and the calculation doesn't. Section 5 also doesn't say what happens to PostgreSQL when Redis is empty after a restart.

**6. 99.99% with one primary (4).** That's 4.3 minutes per month. Two instances of the service don't help when the primary fails, and then nobody can pay. How long does the switch to the replica take, who triggers it, and are payments lost that hadn't reached the replica yet? The last one also breaks promise 1.

**Not planted, but good questions:** "too complex" isn't a reason (7). What does a shop do when the service is away, on a Saturday? 14 minutes were measured for the copy, but does anybody *compare* afterwards? Can somebody guess card numbers? And why May, when the contract ends in June: what if it doesn't work?

If you've found 1, 3 and 5, that's a solid review. If you've found 2 and 4 as well, you've asked "what happens in between?", and that's the question that counts.

</details>

## Let a program ask

You don't have to believe finding 1, 2 and 4. `cardlab` takes the document at its word and tries *every* order of the steps: two shops that each want to take 40 euros from a card with 50, and a customer who looks at the balance.

| Rule | Paid twice after | A wrong balance stays |
|---|---:|---:|
| as in the design | **5 steps** | 9 steps |
| after a miss, ask the primary | 5 steps | 9 steps |
| the database checks again | never | **9 steps** |
| … and after a miss, ask the primary | never | **9 steps** |
| … and the cache only takes what's newer | never | never |
| the database checks, and there's no cache | never | never |

*(All orders, at most 369 states per rule. "Stays" means that everybody's finished, the replica has caught up, and the cache still says something else. Always the same result.)*

The shortest story for the first column:

```text
1. shop A reads 50 from the replica
2. shop A puts 50 into the cache
3. shop A takes 40, the primary has 10 left
4. shop B reads 50 from the cache
5. shop B takes 40, the primary has -30 left
```

**Look at the last two lines of the table.** One adds a version to each entry and a comparison in Redis. The other removes a system. Which one do you suggest? With 58 payments and perhaps 200 requests for a balance per second, PostgreSQL finds a row by its key without noticing ([Module 8](../08-databases/index.md)). So: no cache, until a measurement says that we need one. **The best result of a design review is a box that's gone.**

The second part of the lab does the same with the migration. The way back "at any time" pays twice after five steps. If the new system also tells the old one about each payment until the day of the decision, it never happens. That's work: a few days, in a plan that didn't contain them.

The program has about 240 lines. For a design with money in it, that's cheap. You know the method from [Module 18](../18-testing/07-every-interleaving.md). What's new is *when*: before there's any code.

## Explaining it to people who don't build it

The TSB notice says that the board wasn't told about the risk of the smaller test, because it was seen as "purely technical". In a sense, that's the most expensive sentence of the story. **A technical decision becomes a business decision when its consequence is one.** Then those who bear the consequence must hear about it, in *their* words.

The same decision, for three listeners:

| For whom | What they need | The way back, in their words |
|---|---|---|
| your team | the mechanism | "After the switch, the old database misses all payments. We write to both until June 1." |
| the head of the shops | what can happen, how likely, what they have to do | "If we have to go back in the first two weeks, no customer loses money. After June 1, we can't go back." |
| the management | cost, risk, date, the decision that's *theirs* | "Four days more for a way back. Without it, a mistake on this Monday costs up to a day of payments, about 85,000. We recommend the four days." |

*(600,000 payments per day are in the document. That about one in seven would have to be corrected by hand, at one euro each, is an assumption, and you'd say so.)*

No row is simplified until it's false. They answer different questions. Three rules help:

- **First the decision that you need, then the reason.** Not the history of the project.
- **One number, not nine.** And say where it comes from.
- **Never say "it's safe".** Say what you've tested, and what you haven't.

And the answer to (c), the question for everybody in the room who doesn't understand the drawing: **"How do you know that?"** You don't need any technical knowledge for it. "We have a letter" and "we've done it twice, on Tuesday, and here's the result" are very different answers. A child can hear the difference.

## Disagreeing, and changing your mind

**If you're against it,** say what would convince you. "I don't like Redis" is an opinion. "I'd agree if somebody showed me that 200 requests per second are too much for the database" is an offer. Then there's a measurement instead of a quarrel, and either of you can win it.

**If you're the author,** the review isn't an exam that you pass by having no gaps. Somebody finds a flaw? You've just saved a month. Say "that's right", write it down, and ask whether it changes the *heart* or only a corner. If you defend a sentence longer than two minutes, ask yourself whether you're defending the design or yourself.

**If you've lost,** and it was a fair discussion: write your objection into the record in one sentence, with the number that would prove you right. Then help to build it, properly. (**[Common practice]** Often called "disagree and commit".) If you're right, the number will come, and nobody has to say "I told you so".

**If you change your mind later,** write a new record ([Module 22](../22-advanced-projects/01-documents-that-help.md#decisions) has the form). The most useful line in it is still "I'd change my mind if". For the gift cards:

```markdown
# 0003: No cache in front of the balances

## Decision
The balance is always read from the primary, by its key.

## Consequences
- What a customer sees is what they can spend.
- If the primary is down, nobody sees a balance. But then nobody
  can pay either.
- 260 reads per second on Saturdays. Measured: …

## Against it (M.)
"The website will ask ten times as often once the balance is on the
start page."

## I'd change my mind if
balance requests take more than 10 ms at p99, or the primary is
busier than 50% because of them.
```

## What breaks this approach?

- **The review comes too late.** When the code is written, every finding is an attack. Show the first page after two days, not the finished document after six weeks.
- **Everybody's invited.** With 14 people, nobody feels responsible. Three who've read it are better, among them one who'll *operate* it.
- **Only the final state is reviewed.** Then nobody has looked at the most dangerous day, the one of the switch.
- **A model with a wrong model.** `cardlab` proves something about the rules that I wrote down. If the real program does something else, the proof is worth nothing. It finds flaws. It doesn't sign anything off.
- **Politeness.** "Looks good" is the most expensive sentence. If you find nothing, say what you *looked for*.

## Experiment

```bash
cd projects/labs
go run ./23-expert-practice/cardlab    # 1 s
```

1. Read the two stories for "the database checks again". In which step does the damage happen, and which steps only have to be there because everybody has to finish?
2. In `rules`, combine `newer` *without* `asks`. Predict: does the version in the cache protect the money, too?
3. Change `price` to 20. Now both payments fit. What do the columns say, and is the design correct now?

## Exercises

1. **Design.** Write the migration for the gift cards so that there's a way back for two weeks. Which step comes first, what is compared every night, and what is the last moment at which you can return?
2. **Writing.** Take the last design document that you wrote or read. Mark P, A and W. Which promise has no line?
3. **Decision.** You're the only one in the room who's against a decision. The meeting ends in three minutes. What do you say?
4. **Reasoning.** "We'll put a lock in Redis around each card, then the cache is safe." What do you ask?

<details>
<summary>Solutions</summary>

1. (a) The new system gets all cards, but no shop uses it. Every
   night, it's compared with the old one. (b) Three shops use the
   new one. It tells the old system about each payment, with the ID
   of the payment, so that a repetition does nothing. And the other
   way round, because a card can be used in both kinds of shops! If
   that's too hard, one system has to be the only one that decides,
   and the new one asks the old one at first. That's often the better
   plan. (c) More shops, a week each. (d) The last moment is the day
   on which the old one isn't told any more. That day has a date, and
   somebody signs it. If you noticed that a card isn't tied to a
   shop, so that "three shops first" isn't harmless, you've found the
   seventh fault of the document.
2. Your own answer. Typical: "highly available", without a sentence
   about who switches over.
3. One sentence with a number and an offer: "I think that we lose
   payments when we switch back. I can show it in a day. Can we
   decide on Thursday?" Not: "I have a bad feeling."
4. What happens to the lock when its holder pauses for longer than it
   lasts ([Module 13](../13-consensus-and-coordination/10-locks-and-leases.md))?
   Does the website take the lock, too, when it fills the cache? And
   why a lock, if a condition in the `UPDATE` protects the money in
   the place where it is? The cache would still need a rule of its
   own.

</details>

## Common misconceptions

- **"A review is there to approve something."** It's there to find the sentence that's wrong while it's still only a sentence.
- **"If nobody objects, everybody agrees."** Usually, nobody has read it. Ask each person for one worry.
- **"We can always go back."** With the program, yes. With the data, only if somebody has planned it.
- **"Management doesn't understand that."** They understand "four days more, or up to a day of payments that we can't correct". They only have to be told.

## Interview perspective

"Tell me about a design that you argued against." Weak: a story in which you were right and the others were stupid. Strong: what you were worried about, which number would have decided it, what you did when you lost, and what happened then. Perhaps the others were right. Then say so. The second classic is a flawed design on the whiteboard. Begin with the promise, not with the boxes: "You promise that no card is overdrawn. Show me the line that makes sure." Follow-ups: how do you migrate, and how do you explain it to somebody from sales?

## Solution to the prediction

(a) Five. (b) Yes. The money is safe then, and the *display* is wrong for up to an hour. Reading from the primary doesn't help. (c) "How do you know that?"

## Summary

- Look for the sentence on which everything depends, and ask what happens if it's false.
- Promises, assumptions, words that hide work. Then five rounds, and the fourth one is the way there and back.
- A small program that tries all orders is cheaper than a discussion, and it comes before the code.
- Different people need different answers about the same decision, and none of them may be false.
- Say what would change your mind. Then a quarrel becomes a measurement.

## Further reading

- [Final Notice: TSB Bank plc](https://www.fca.org.uk/publication/final-notices/tsb-bank-plc-2022.pdf) — Financial Conduct Authority, 2022 (type: report). Read section 2 (seven pages), and mark for each failing who knew about it.
- [Design Docs at Google](https://www.industrialempathy.com/posts/design-docs-at-google/) — Malte Ubl (type: article). When a document is worth it, and what the discussion is for.
- [Module 20: The design interview](../20-system-design/23-interview-perspective.md) (type: chapter in this book). The same conversation, with a clock.
