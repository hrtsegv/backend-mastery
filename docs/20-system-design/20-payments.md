---
title: "On Christmas Day, a bank made 75,000 payments twice"
sidebar_label: "Case study: payments"
description: "200,000 card payments per day, and the truth about them is in somebody else's books. Without a key, 1,086 people pay twice. With a key, nobody does, and 2,198 entries in our list are still wrong. Why unknown is a state, why nobody tells you what didn't happen, and how an empty bank account protects better than code."
---

# On Christmas Day, a bank made 75,000 payments twice

On December 25, 2021, the British bank Santander carried out the payments of 2,000 business customers: wages, suppliers, rent. Because of [a scheduling issue](https://www.cbsnews.com/news/santander-bank-seeks-to-recover-175-million-christmas-mistake), it carried out about 75,000 of them a second time. £130 million left the house, and this time, it was the bank's own money.

If you've written 75,000 wrong rows into your database, you write an `UPDATE`. But this money was now in accounts at Barclays, HSBC and NatWest. The bank had to [talk to its competitors](https://www.irishtimes.com/business/financial-services/santander-races-to-retrieve-130m-wrongly-paid-out-to-customers-in-britain-1.4766143), who had to talk to their customers, and some of these might have spent it already.

That's what's different about money. In all other chapters, the truth is in a system that we've built. Here, it's in the books of others. What we have is a list of what we *believe*.

:::note[Attempt first]
Take 45 minutes and an empty [design sheet](./01-the-design-method.md#the-design-sheet). An app for charging electric cars: 200,000 charges per day, €14 on average, at the stations of 900 operators. Drivers pay by card, through a payment provider. The operators get their money once a week, minus our commission. Design the way of the money, from "the car is full" to "the operator has been paid".

Predict as well: (a) The provider doesn't answer 0.4% of the calls, and once for ten minutes, it doesn't answer at all. Your program then tries again, up to three times. How many of the 200,000 people pay twice? (b) Now each payment has a key, so that nobody pays twice. How many entries in *your* list are wrong after ten days: 0, 200 or 2,000? (c) The provider sends you a list of its payments. How many of them could you find in yours by the amount?
:::

## The hard part

*The truth is in somebody else's books, and we only have a guess about it.*

This follows from [Module 11](../11-distributed-foundations/01-partial-failure.md): a call without an answer may have been carried out. For a cache entry, that's a detail. Here, it's the system.

## Three answers, not two

`matchlab` sends one day's payments to a provider, with four different programs:

| If there's no answer | Paid twice | Wrong in our list after 10 days | "Unknown" | Euros wrong |
|---|---:|---:|---:|---:|
| Try again, up to three times | **1,086** | 2,798 | 0 | 55,073 |
| The same, with a key | 0 | **2,198** | 0 | 36,053 |
| Write "unknown", and wait for a message | 0 | 40 | **626** | 615 |
| And compare the two lists every night | 0 | **0** | **0** | 0 |

*(Our assumptions: four of five calls without an answer are carried out all the same, during the outage one of three. 0.5% of the provider's messages come late or never. In 0.4% of the cases, the driver's bank takes the money back days later.)*

The second line is where many teams stop. There's an idempotency key, nobody pays twice, and that's celebrated. But the list is wrong 2,198 times. After three attempts without an answer, the program writes "not paid". In seven of ten cases, that isn't true, because one of the three was carried out. And when money goes back later, nobody listens.

A payment has three possible answers: *paid*, *declined*, and **unknown**. Unknown isn't an error. It's a state, with rules of its own:

```text
created    the row exists. Nothing has left the house yet
asked      written BEFORE the first call. Now it may have happened
paid       the provider says so
declined   the provider says so
unknown    we've asked, and nobody answered. Ask again, with the same key
returned   it was paid, and the money has gone back
```

What does the driver see while it's unknown? "We're checking your payment." What isn't allowed? A new payment for the same charge. Who ends this state, and by when? If your design has no answer to this last question, "unknown" becomes a graveyard.

The key is **our own number for the payment**. It's created with the row, before the first call, and never inside the loop that repeats. It also has an end: Stripe removes a key [after at least 24 hours](https://docs.stripe.com/api/idempotent_requests), and after that, the same request is a new payment **[Implementation detail, API v1 in December 2026]**. So on the first day, you repeat. Later, you only *look*.

## Nobody tells you what didn't happen

The third program waits for messages from the provider. That's the usual way, and it's nearly right. What remains after ten days?

| We say | The provider says | Number | Euros |
|---|---|---:|---:|
| unknown | **nothing happened** | **624** | 10,562 |
| unknown | paid | 2 | 30 |
| paid | paid, and given back | 40 | 615 |

The first line can't be repaired with better messages. The provider sends a message when it has done something. Our request never reached it, so there's nothing to report. 624 drivers have charged their cars, and nobody will ever ask for the money. No error, no alarm, €10,562 on one day.

The third line has a human reason. A colleague in the support team gave the money back, by hand, on the provider's website. That happens in every company.

So the nightly comparison isn't a safety net below the real system. **It's the only part that can see what's missing.** Design it first.

## The comparison

Every night, the provider offers a list of everything that has moved. Comparing 195,000 lines takes 9 milliseconds. The hard part is something else: which line belongs to which? By the amount, you'd find 1,228 of 194,374 payments, **0.6%**. The most frequent amount appears 161 times on one day.

That's why our own number travels with every request, and comes back in every line. *Does your list contain our number?* Ask this before you sign a contract with a provider. It's the most important technical question.

There are three kinds of differences, and each has an owner:

| Difference | Usually | What happens |
|---|---|---|
| They have it, we don't | our program died before writing it down | take it over, automatically |
| We have it, they don't | never carried out, or still on its way | wait for two days. Then ask the driver again, once |
| Both have it, with different amounts | a mistake in one of two programs | a person |

A second comparison follows: what the provider says it has sent us, against what has arrived **in our bank account**. Between the two are fees, returned payments and holidays. Only when both agree does a euro really exist.

And one alarm is above all others: *the comparison didn't run last night.* You know [why](./17-job-scheduler.md#the-job-that-didnt-begin).

## Paying out

200,000 × €14 × 7 days: once a week, €19.6 million go to 900 operators. A mistake at the entrance costs €14. Here, it costs the company. That was the bank's Christmas.

Four locks, and only the first one is code:

1. **One row for each operator and week,** with a unique index on both. The second attempt can't create it.
2. **A sum that somebody looks at.** If this week's total is 30% away from last week's, nothing leaves without a person.
3. **Two people** for every payout that isn't on the schedule.
4. **An account that's nearly empty.** The payouts go from an account of their own, and it gets exactly this week's sum. If the program runs twice, the second run fails, because there's no money. No bug of ours can overcome that.

The fourth lock costs nothing, and it's the strongest one. Look for this kind of limit whenever a mistake would be expensive: one that doesn't know our program, and doesn't believe it.

## The architecture

```mermaid
flowchart LR
  P["Payments:<br/>state and key"] <-->|"our number"| X["Provider"]
  X -->|"its list,<br/>at night"| N["Comparison"]
  P --> N
  N --> W["Payouts:<br/>own account"]
```

**Before the car gets power,** we reserve an amount, €50 for example, and [take what was used](https://docs.stripe.com/payments/place-a-hold-on-a-payment-method) at the end. If the provider doesn't answer at the beginning, a driver is standing in the rain. We let known customers charge. That's a decision and not a technical question: at €14 each, a driver who can't charge costs more than one who doesn't pay.

**The load:** 200,000 per day are 2.3 per second, perhaps 10 in the evening. One PostgreSQL with a standby. The numbers are small for nearly every company, and nobody believes it.

**What's missing on purpose:** who's owed how much at which moment? That needs *accounts*, a ledger. You'll design one yourself in the grand checkpoint of [Stage 6](../00-orientation/04-milestones.md). Here, a table of payments, one of payouts, and corrections as new rows are enough.

| Rejected | Because | What would change our mind |
|---|---|---|
| Repeat until it works | 1,086 people pay twice | – |
| One transaction with the provider | it [doesn't take part](../13-consensus-and-coordination/08-distributed-transactions.md) in ours | – |
| Trust the messages alone | 626 payments stay unknown forever | – |
| Two providers from the start | two lists, two comparisons, and new ways to pay twice | an outage that costs more, or ten times the volume |
| Store card numbers ourselves | then our whole company is a target, and is audited like one | – |

**Promises.** We never take money twice for one charge. No payment stays unknown for more than a day. Every euro in our bank account belongs to a payment, or it's on a list with a name next to it.

**Five failures.**

1. *The provider is gone for an hour.* The stations go on. Payments are "unknown", and they're asked again later, slowly.
2. *Our program dies between the call and the answer.* The row says "asked". Another worker asks again with the same key.
3. *Messages come twice, late, or in the wrong order:* "given back" before "paid". Stripe says openly that the [order isn't guaranteed](https://docs.stripe.com/webhooks#event-ordering). So a message is only a hint: *look at this payment again.* Then we ask for its state now.
4. *This morning, there are 5,000 differences.* Don't let a program correct them. Usually, the list is incomplete, and not the payments. Above 200, everything stops, and the payouts wait.
5. *An operator was paid, and then the drivers' banks take the money back.* They usually have [120 days](https://docs.stripe.com/disputes/how-disputes-work) for that. It's subtracted from the next payout. For new operators, we keep a part for some weeks.

**Attackers.** Thieves test stolen cards with small amounts, so there's a limit for each device and card. Our own support team can give money back, so that needs a reason, a limit, and a second person above it. The most expensive attack is a simple mail: "We're an operator, and our bank account has changed." A new account is confirmed on a second way, and it's used only after a week.

**What we watch.** Payments that have been unknown for more than an hour. Last night's differences, in euros. The share of declined cards for each bank: if it goes from 2.5% to 6%, that's lost money without a single error.

## Ten times, a hundred times

At **10×**, two million payments per day are 23 per second. For the database, nothing happens. But now it's €10 billion per year, and a tenth of a percent less in fees is €10 million. So a second provider is worth it, because of the price and not because of the load.

At **100×**, 230 payments per second would still fit on one machine. You'd be one of the big payment companies yourself by then, and the design would be about licenses and countries.

At **a hundredth**, 2,000 charges per day, don't pay anybody out yourself. Providers have a product for this. But keep your own number, the state "unknown", and the nightly comparison. It can be a script of 50 lines.

## What breaks this design?

- **A new key for each attempt.** Somebody cleans up the code, and the key is now created inside the loop. All tests are green, and people pay twice again. Write a test in which the first answer gets lost ([Module 18](../18-testing/03-the-fake-that-lies.md)).
- **Two midnights.** The provider's day ends at midnight UTC, and ours in Berlin. Every night, one or two hours of payments look like differences. Something becomes a difference only after two days.
- **Money as a decimal fraction.** Store whole cents and the currency. And decide once who gets the half cent when 12.5% of €13.99 are split.
- **The quick `UPDATE`.** Somebody corrects a difference directly in the database. The number is right now, and nobody can explain it. A correction is a new row, with a reason and a name.

## Experiment

```bash
cd projects/labs
go run ./20-system-design/matchlab     # 1 s
```

1. The outage takes two hours instead of ten minutes (`outageEnds`). Predict how many people pay twice in line one, and how many entries are wrong in line two.
2. The provider's messages become perfect: `neverMessage` and `lateMessage` are 0. How many payments stay unknown in line three?
3. Nobody's bank takes money back any more (`takenBack = 0`). What's left in line two, and where does it come from?

## Exercises

1. **Calculation.** The commission is 12%, and the provider takes 1.5% + €0.10 for each payment, from us. What's left of a charge of €14? If a double payment costs €20 of work and a fee of €15, how many per day would use up the profit of all 200,000 charges? Why is it still a disaster long before?
2. **Decision.** The provider doesn't answer. What do you do now, in an hour, and tomorrow, for (a) €14 for a charge, (b) the monthly bill of a company, €900, (c) giving back €14, (d) a payout of €21,000?
3. **Debugging.** This morning, there are 1,900 payments that we have and the provider doesn't. All are from between 22:00 and midnight. What's the most likely reason, and how do you check it in five minutes?
4. **Design.** Add a second provider. A payment is unknown at the first one. May you try the second one? What does the driver see, and what would have to be true so that you may?

## Common misconceptions

- **"We have an idempotency key, so our payments are right."** Nobody pays twice. 2,198 entries were still wrong.
- **"A timeout means that it failed."** It means that you don't know.
- **"The webhook tells us everything."** Never what didn't happen.
- **"Payments need a special database."** They need 2.3 transactions per second, three answers and a comparison.

## Interview perspective

"Design a payment system" is a question about failure, and not about throughput. Say in the first minute that it's 2.3 per second. Then draw the three answers, and explain where the key is created. Most candidates get that far. The step that shows experience is the comparison: name the 624 payments that no message will ever mention. If you're asked how you'd prevent the Christmas mistake, begin with the unique row, and end with the account that contains only this week's money.

## Solution to the prediction

(a) **1,086.** (b) **2,198.** With a key, nobody pays twice, but after three silent attempts, the program writes "not paid", and that's wrong in seven of ten cases. Later returns are never noticed. (c) **0.6%.** Without your own number in the provider's list, you can't compare anything.

## Summary

- A payment has three answers. "Unknown" is a state with an owner and an end.
- The key is your own number, created before the first call. It prevents double payments. It doesn't make your list right.
- Nobody sends a message about what didn't happen. Only a comparison of both lists finds it.
- A message from the provider is a hint to look again.
- Protect payouts with limits that don't trust your code: a unique row, a person, and an account with only this week's sum.

## Further reading

- Stripe, [*Receive Stripe events in your webhook endpoint*](https://docs.stripe.com/webhooks) (type: documentation). Repeats, order, and how long they try. Read it as a list of failures that you have to expect.
- Stripe, [*Payout reconciliation report*](https://docs.stripe.com/reports/payout-reconciliation) (type: documentation). How the list looks that you compare with your own.
- Kleppmann, [*Accounting for Computer Scientists*](https://martin.kleppmann.com/2011/03/07/accounting-for-computer-scientists.html), 2011 (type: blog post). Accounts as a graph. A good preparation for the ledger of the grand checkpoint.
