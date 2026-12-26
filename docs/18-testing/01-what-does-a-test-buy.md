---
title: "46 checks were green, and the first customer paid 22 cents"
sidebar_label: What does a test buy?
description: "A test costs time every day and pays off only when it finds something. 24 planted errors against five kinds of tests show which kind finds what, why nearly nothing is found twice, and how to choose tests by risk and not by the shape of a pyramid."
---

# 46 checks were green, and the first customer paid 22 cents

*This story is constructed. The numbers are measured below.*

A small shop goes live. Its rules for prices, vouchers and payments have unit tests, its queries have been tested against a real PostgreSQL, and its handlers have been tested as well: 46 checks, all green. The first customer buys for €22.90. On their bank statement: €0.22.

The shop sent `22.90` as a number of euros, and the payment provider expects whole cents. The fake provider in the tests accepted any number. So nobody had made a mistake in their *own* part, and nobody had tested the place in between.

:::tip[Predict first]
There are 24 errors in this shop: 4 in price rules, 5 in the logic of a payment, 8 around SQL, 4 in the HTTP layer, 2 in the wiring and 1 towards the provider. Five test suites look for them: unit tests, properties, tests with a real database, handler tests, and end-to-end tests. Which one finds the most? How many errors are found by *more than one* suite?
:::

## A test is a purchase

You pay for a test when you write it, each time it runs, each time it's red without a reason, and each time somebody has to change it because the code was rearranged. What you get in return is one thing only: **the chance that it turns red when something is wrong.** A test that can't turn red is worthless, however much coverage it adds ([Module 6](../06-go-production/12-testing-in-go.md) showed this with real numbers).

So three questions decide about each test, and "is it a unit test?" isn't one of them:

1. **What could go wrong here, and how bad would it be?**
2. **Where does this error live?** In a rule, between two components, in the order of events, in a crash?
3. **What's the cheapest test that passes through this place?**

## 24 errors, five suites

`suitelab` contains the shop from the story. Each of the 24 errors can be switched on alone, and then all five suites run.

| Where the error is | Errors | Unit | Property | Database | Handler | End to end |
|---|---:|---:|---:|---:|---:|---:|
| Price rules | 4 | 2 | 2 | – | – | – |
| Payment logic | 5 | 5 | – | – | – | 2 |
| SQL | 8 | – | – | 7 | – | 2 |
| HTTP | 4 | – | – | – | 4 | 1 |
| Wiring | 2 | – | – | – | 1 | 2 |
| Provider | 1 | – | – | – | – | 1 |
| **Found** | **24** | **7** | **2** | **7** | **5** | **8** |
| Found by nobody else | | 5 | 2 | 5 | 3 | 2 |
| Checks in the suite | | 17 | 4 | 14 | 11 | 7 |
| Time for one run | | 10 µs | 1.6 ms | 19 ms | 0.2 ms | 10 ms |

**Look at the empty cells.** Of the 23 errors that were found, 17 were found by exactly *one* suite. The suites hardly overlap. A unit test for SQL can't exist, because the error is in what PostgreSQL makes of the text. An end-to-end test for "a voucher is valid one day too long" could exist, but nobody writes it, because it needs a customer with the right voucher on the right day.

**Each kind finds errors at the border that it crosses.** That's the real order behind the names:

- *Unit*: rules, that is, everything that can be calculated.
- *Property*: rules that you've understood, but for inputs that nobody thought of ([Chapter 5](./05-properties-and-models.md)). Rounding per line, and an overflow at 32 bits.
- *Database*: the border between Go and SQL.
- *Handler*: the border between HTTP and Go.
- *End to end*: the assembly. The address that isn't passed on, the euros that should be cents.

**The end-to-end suite finds the most, with only 7 checks.** That's the argument of its fans, and it's true. But look at what it *says*:

```text
an order without a voucher can't be read
  database    can't scan into dest[2] (col: voucher):
              cannot scan NULL into *string
  end-to-end  refused: 500
```

The first message is half of the repair. The second one is the beginning of an investigation. A test is also paid for in the minutes between "red" and "I know why". And of its eight errors, six were also found further down, earlier and with a better message. Only two belong to it alone. So you need it, and you need *little* of it.

### The one that nobody found

One error slipped through all five: two payments for the same order at the same time both succeed. And that's not for lack of a test. The database suite contains a check for precisely this case. It starts two payments at once and looks at the result. With the error in the code, it was green in 200 of 200 runs.

With a small change to the *test*, it's red in 200 of 200. What's missing is a topic of its own, and [Chapter 7](./07-every-interleaving.md#races-in-the-database) has the solution. Here, the lesson is a different one: **a check that has never been red has proven nothing.** Its name says what it should find. Only the planted error says what it finds.

## The pyramid, and what it assumes

You know the picture: many unit tests at the bottom, few end-to-end tests at the top. As a rough proportion, Google's book on software engineering mentions [80% narrow, 15% medium and 5% large tests](https://abseil.io/resources/swe-book/html/ch11.html). There are counter-proposals: a trophy, a honeycomb, a diamond.

The pyramid isn't a law. It's a *conclusion* from two assumptions:

1. **Tests higher up are more expensive**: slower, less reliable, harder to understand when they fail.
2. **Most errors can be found at the bottom.**

Check both for your own system. In our lab, the database suite takes 19 ms for 14 checks against a real PostgreSQL, plus one second for the start of the container. When the pyramid was drawn, that was a matter of minutes. And a service that mostly takes JSON and writes rows has hardly any rules, so its errors live at the borders. For such a service, a "diamond" with many database tests isn't a failure of discipline. It's right. For a pricing engine or a parser, it would be wrong.

So the names of the levels are less useful than their properties. Google's book sorts tests by **size**, which means by what they're *allowed* to do, and not by how much code they touch:

| Size | May use | So it is |
|---|---|---|
| Small | one process, no network, no disk, no `sleep` | fast, and always gives the same result |
| Medium | one machine, several processes | realistic at one border |
| Large | anything | realistic, slow, sometimes red for no reason |

**[Common practice]** Write each test as small as the *error* allows, and no smaller. A race in SQL doesn't fit into a small test. A rounding rule doesn't need a large one.

## From the risk to the test

This is the procedure for the rest of this module, and it's also a good answer to "how would you test this?":

1. **List what must never happen**, in the language of the business. "A customer pays twice." "A confirmed write disappears."
2. **For each item: how could it come about?** Follow the path through the system.
3. **Find the place**, and the smallest test that passes through it.
4. **Plant the error, and watch the test turn red.** Otherwise you have only written down a wish.

| The error lives in … | An example alone won't do, because … | Tool |
|---|---|---|
| a rule | there are inputs nobody thinks of | [properties](./05-properties-and-models.md) |
| a format from outside | the sender isn't friendly | [fuzzing](./06-fuzzing.md) |
| the border to a database | the fake is too kind | [real dependency](./03-the-fake-that-lies.md) |
| the border between teams | both sides are "right" | [contract](./04-contracts.md) |
| the order of steps | the scheduler never shows it | [every interleaving](./07-every-interleaving.md) |
| a crash | it can happen at every write | [simulated disk](./08-crash-at-every-write.md) |
| the interplay of nodes | it takes eight events in a row | [simulation](./09-a-world-from-one-seed.md), [histories](./10-judging-histories.md) |
| time | it needs three days | [soak test](./11-soak-and-load.md) |

You'll notice that the table doesn't contain "more examples". Most expensive errors are of a kind where the next hundred examples don't help either.

### How good are your own tests?

Coverage says which lines ran. What you want to know is which errors would be *noticed*, and there's a direct way to find out: put errors in. **Mutation testing** does this by machine. It turns `<` into `<=`, deletes a line, and looks at whether a test turns red. Google shows such surviving mutants to developers [during code review](https://homes.cs.washington.edu/~rjust/publ/mutation_testing_practices_icse_2021.pdf), and only in the lines that have just been changed, because a list for the whole program is unusable.

By hand, it's an exercise for a quarter of an hour, and more honest than any percentage: plant five errors that would really hurt, and count.

## What you don't test

Every list of risks contains items that you leave alone on purpose. Write them down as well:

- **What somebody else has already tested.** That `encoding/json` can read numbers isn't your risk. That your struct has the right tags is.
- **What breaks loudly and is repaired within minutes.** An internal report that crashes on a Monday doesn't need an end-to-end test.
- **What can't be reproduced, but can be noticed.** An alert on the difference between "ordered" and "paid" finds errors for which nobody had a test. Observability is a part of the test strategy, and not its competitor.

## What breaks this design?

- **The risk list is as good as the imagination of whoever writes it.** That's why this module contains tools that generate cases: properties, fuzzing, simulation. And that's why each production incident is a new line in the list.
- **Planted errors resemble the errors that you know.** Our 24 come from experience, and somebody else would have planted others. Trust the *order of magnitude* and the empty cells, and not "7 against 5".
- **A suite can be too good.** If each rearrangement of the code turns 60 tests red although nothing is broken, the tests check *how* and not *what*. The price is that nobody rearranges anything any more.
- **The number of tests as a goal.** It can be increased without finding a single error more.

## Experiment

```bash
cd projects/labs
go run ./18-testing/suitelab     # about 10 seconds, needs Docker
```

1. Choose three errors from the list in `shop.go`, and predict which suites find them, before you look at the output.
2. Write the missing check for "the amount is sent in euros" so that it runs *without* an end-to-end test. Which assumption goes into your fake, and who guarantees that the assumption is right? (That's [Chapter 4](./04-contracts.md).)
3. Remove the end-to-end suite in your mind, then the unit suite. How many errors do you lose each time? Which of these would you have noticed in production first?

## Exercises

1. **Calculation.** A test costs 2 hours to write, and is red for no reason once a month, which takes 20 minutes each time. It finds one error in three years, and that error would have cost 3 hours of downtime and 6 hours of work. Was it worth it? At which rate of false alarms does the answer change?
2. **Decision.** For a service of yours, list the five worst things that could happen. Which test, by name, would turn red for each one? Where you can't name one, you've found your next test.
3. **Judgement.** A colleague wants to delete all unit tests, because "the end-to-end tests cover everything anyway". Use the table to answer with two numbers. What do you concede?
4. **Practice.** Plant five errors in a project of yours that would really hurt. How many are noticed?

## Common misconceptions

- **"More tests mean more safety."** More tests of the same kind look at the same place more often.
- **"End-to-end tests are the only realistic ones."** They're realistic for the one path that they take. The other 400 paths are exactly as untested as before.
- **"The pyramid is outdated"**, or **"the pyramid is right"**. It's a calculation with your costs and your errors. Do the calculation.
- **"We have 90% coverage."** The check for the double payment covered every line, too.

## Interview perspective

"How would you test this?" is asked in nearly every system design interview. Weak answers list the levels: unit, integration, end to end. Strong answers begin with "what must never happen here?", name two or three concrete errors, and give for each one the smallest test that would notice it. If you add which risk you'd *not* cover with a test and how you'd notice it instead, you've shown judgement and not vocabulary.

## Solution to the prediction

The **end-to-end** suite finds the most: 8 of 24, with 7 checks. Unit and database tests find 7 each, handler tests 5, properties 2. Only **6** errors are found by two suites, none by three, and one by nobody. If you'd expected a lot of overlap, you're in good company: that expectation is why people think that one kind of test can replace another.

## Summary

A test buys the chance of turning red when something is wrong, and it's paid for every day. Different kinds of tests hardly overlap, because each one finds errors at the border that it crosses. The pyramid follows from assumptions about costs that you should check for your own system. So start from the risk, ask where the error lives, choose the smallest test that passes through that place, and plant the error to see whether the test can turn red at all.

## Further reading

- [Software Engineering at Google, Chapter 11: Testing Overview](https://abseil.io/resources/swe-book/html/ch11.html) — Adam Bender (type: book chapter). Sizes instead of levels, and what a large organization has learned from its own mistakes.
- [Does Mutation Testing Improve Testing Practices?](https://homes.cs.washington.edu/~rjust/publ/mutation_testing_practices_icse_2021.pdf) — Petrović, Ivanković, Fraser, Just, 2021 (type: paper). 15 million planted errors in code review at Google, and whether they resemble real ones.
- [How SQLite Is Tested](https://www.sqlite.org/testing.html) (type: documentation). 590 times as much test code as program code. Read it as a list of *risks*, each with its own kind of test.
