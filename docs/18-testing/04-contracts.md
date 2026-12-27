---
title: "Both teams had green tests, and the bill said 23 cents"
sidebar_label: Contracts
description: "Thirteen changes to an API, three kinds of checks, and what really happens at two consumers. A comparison of schemas gives false alarms and misses changes of meaning; a contract knows who uses what. And one change slips through everything, because somebody relied on something that nobody had promised."
---

# Both teams had green tests, and the bill said 23 cents

*This story is constructed. The numbers are measured below.*

The orders team cleans up its API. Prices are now sent in euros and no longer in cents, and in the same commit, all tests are adapted. Everything's green. The description of the API hasn't changed: `total_cents` is still an integer.

The invoice team hasn't changed anything, so all its tests are green as well. They run against an example answer that somebody copied into a file a year ago. At noon, 200 customers get a bill for €0.23.

Neither team has a bad test suite. Each one has checked its own half. **The agreement between them wasn't in either.**

:::tip[Predict first]
There are 13 changes to an answer of an API. Two consumers use it. (1) How many of the 13 really break something for one of them? (2) A tool compares the schemas before and after. How many of the harmful changes does it miss, and how often does it raise a false alarm? (3) Is there a change that breaks a consumer, although *no* check could have been expected to find it?
:::

## Three ways to check an agreement

**Comparing schemas.** A tool looks at the description before and after (OpenAPI, protobuf, JSON Schema) and knows rules: removing a field is dangerous, adding one isn't. Nobody needs to know the consumers. [`buf breaking`](https://buf.build/docs/breaking/rules/) does this for protobuf. [Module 14](../14-messaging/12-schema-evolution.md) showed the rules for events that are stored for years.

**Contracts written by consumers.** Each consumer writes down what it *uses*: this request, these fields, values of this kind. The provider runs all contracts against its new version, before it's released. The best-known tool is [Pact](https://docs.pact.io/), and its documentation names the main advantage: only the parts that are really used get tested.

**Contracts with a known example.** The same, but the provider first creates the state that the contract describes: "there's an order with 2 pieces of a, 1 of b, for 22.90". Then the *value* can be compared, and not only its kind.

## Thirteen changes

`contractlab` makes each change to a real HTTP server, runs the three checks, and then lets two real consumers use it: one that writes bills, and a warehouse.

| Change | Schema | Contract | + example | What happens |
|---|---|---|---|---|
| New field | · | · | · | nothing |
| Unused field removed | **false alarm** | · | · | nothing |
| Used field removed | found | found | found | wrong time on the bill |
| Field renamed | found | found | found | bill without a sum |
| Number becomes text | found | found | found | consumer crashes |
| Field may be `null` | found | found | found | wrong time on the bill |
| New value for the status | found | found | found | reminder, although paid |
| **Cents become euros** | missed | missed | found | bill for 0.23 |
| Time without a zone | missed | found | found | wrong time on the bill |
| **Lines in another order** | missed | missed | missed | wrong box is packed first |
| Unknown order: 200 and `{}` | found | found | found | empty parcel |
| At most 10 instead of 100 | found | found | found | can't order 50 any more |
| Status in capitals | missed | found | found | reminder, although paid |

| | Schema | Contract | + example |
|---|---:|---:|---:|
| Harmful changes found, of 11 | 7 | 9 | 10 |
| Missed | 4 | 2 | 1 |
| False alarms | 1 | 0 | 0 |

There's no column for the provider's own tests, and that's on purpose. Whoever changes an answer *intentionally* changes the test in the same commit. The provider's tests protect against accidents, not against decisions.

### What the comparison of schemas can't know

It makes two mistakes, in opposite directions:

- **It doesn't know who uses what.** The field `note` is read by nobody. The tool prevents its removal, for good reasons: it can't know. Over the years, this makes APIs in which nothing is ever removed.
- **It doesn't see meaning.** 2290 and 23 are both integers. `PAID` and `paid` are both strings, if nobody declared an enum. A time without a zone is still a string. What isn't in the schema can't be compared, so the first improvement is a stricter schema: `enum`, `format: date-time`, `minimum`, and a unit in the field's name.

### What a contract can't know

The change from cents to euros also slips through the simple contract, because it says "a number". Only the known example makes the difference: *this* order costs 2290.

And the lines that come in another order are missed by everything. The warehouse packs the first line first. It has never told anyone, because it never *noticed*: the order had been the same for two years. A contract contains what somebody knows about their own dependencies. This has been called [Hyrum's law](https://www.hyrumslaw.com/): with enough users, every observable behavior will be relied on by somebody.

Against this, no comparison helps, but a trick does: **don't let behavior that you haven't promised become a habit.** Shuffle the lines in the test environment. Go does the same with the order of its maps, and that's why hardly any Go program depends on it.

## How a contract works in practice

```mermaid
sequenceDiagram
    participant I as Invoice (consumer)
    participant B as Contracts
    participant O as Orders (provider)
    I->>I: test against a fake that's built from the contract
    I->>B: contract: "GET /orders/1 → total_cents: 2290, …"
    O->>B: get the contracts of all consumers
    O->>O: create the state, send the requests, compare
    O->>B: result for this version
    O->>B: may this version go to production?
```

Two details decide whether it's worth it.

**The consumer's fake comes from the contract.** Otherwise, the consumer tests against one idea of the provider, and the provider is checked against another. With Pact, the contract is *created* by the consumer's test: whatever the test expects from the fake is written into the contract. So nobody can forget to maintain it.

**The question before the release is about versions.** Not "is the newest version of orders compatible with the newest version of invoice?", but "is it compatible with the version of invoice that's in *production* right now?" The invoice team may have finished the adaptation, and it may not be live yet. Pact calls this question [`can-i-deploy`](https://docs.pact.io/pact_broker/can_i_deploy). The same is true for a rollback: the old version has to fit the consumers that are live by then.

**[Common practice]** A contract contains as little as possible. If the consumer only needs `total_cents`, then only that's in there. A contract that compares the entire answer turns every new field into an alarm, and after three weeks, nobody takes it seriously.

### It works without a tool

For two services in one repository, a Go package that both import is enough:

```go
// Contract: what invoice expects of orders. orders runs it in its
// own tests against its real handler, on a server with known data.
func Contract(t *testing.T, url string) {
	o := get(t, url+"/orders/paid-example")
	if o["total_cents"] != 2290.0 {
		t.Errorf("total_cents = %v, want 2290", o["total_cents"])
	}
	_, err := time.Parse(time.RFC3339, str(o["paid_at"]))
	if err != nil {
		t.Errorf("paid_at: %v", err)
	}
	if code := status(t, url+"/orders/unknown"); code != 404 {
		t.Errorf("unknown order: %d, want 404", code)
	}
}
```

That's the [common suite from the last chapter](./03-the-fake-that-lies.md#the-same-tests-for-both), across a team boundary. The tools are worth it when the repositories, languages and release times are different.

## Which one, when?

| Situation | Choice |
|---|---|
| Public API, consumers unknown | schema comparison as a barrier, plus versions and long transition periods |
| A few internal consumers, known | contracts |
| One team owns both sides | a common package, or generated types plus one test for both |
| Events that are stored | schema registry ([Module 14](../14-messaging/12-schema-evolution.md#who-checks-it)), because old ones are read again |
| Somebody else's API (payment, maps) | a contract of *yours* against their sandbox, nightly |

The last line is the one from [Chapter 1](./01-what-does-a-test-buy.md): 22 cents instead of €22.90. The provider will never run your contract. So you run it yourself, and it finds out both whether you've understood them correctly, and when they change something.

For protobuf, `buf breaking` has levels, and the choice says what you want to protect. `FILE` and `PACKAGE` protect generated *code*, so renaming a field is an alarm. `WIRE` only protects the bytes, where names don't occur. If your messages are also sent as JSON, names are part of the format, and you need `WIRE_JSON`. **[Guaranteed]** by the [documentation](https://buf.build/docs/breaking/rules/)

## If you really have to break it

Sometimes the change is right, and then the procedure has three releases and not one ([Module 8](../08-databases/13-operations.md) calls it *expand and contract*):

1. **Offer both**: `total_cents` stays, `total: {amount, currency}` is added.
2. **Move everybody**, and *measure* who still uses the old one. With contracts you can read it off. Without contracts, you need a counter for each consumer.
3. **Remove it** when no contract mentions it any more.

[Module 21](../21-production-engineering/03-compatibility.md) lets old and new versions run next to each other during such a change, and counts what goes wrong if one of the releases is left out.

Never reuse a name with a new meaning. In the table, that's the row that slips through two of three checks, and the one with the most expensive consequence.

## What breaks this design?

- **Contracts nobody owns.** If the provider's pipeline is red because of a contract from a service that was switched off a year ago, the check gets switched off as well. Contracts need an owner and an end.
- **Provider states are work.** "There's a paid order" has to be created in the provider's tests. With 40 consumers and 200 states, that's a system of its own. Keep the states few and named.
- **A contract isn't a functional test.** Whoever writes "with a voucher of 10% the price is …" into it tests the *other* team's logic. The provider can then no longer change its own rules.
- **It looks at one call at a time.** Whether "order, pay, ship" works *together* isn't in any contract. For that, there's a small number of end-to-end tests.
- **Time behavior is missing.** Timeouts, retries and duplicates are part of the agreement, too, and hardly anybody writes them down ([Module 17](../17-reliability/04-timeouts-across-the-graph.md)).

## Experiment

```bash
cd projects/labs
go run ./18-testing/contractlab     # 1 second
```

1. Add a 14th change: `paid_at` has fractions of a second now. Predict all four columns.
2. Add a third consumer that *shows* the note. Which rows change?
3. Make the lines come in random order in the old version, too. What does the warehouse have to do then, and which row disappears from the table?

## Exercises

1. **Practice.** Take an API that you use. Write down the five fields and three error cases that you really depend on. Does the provider know?
2. **Review.** The orders team wants to add the status `partly_paid`. Is this a new feature or a breaking change? For whom? What would have to be in the consumer's code from the beginning so that it isn't one?
3. **Design.** Your public API has 3,000 unknown customers. You want to remove the field `note`. Describe the way, with durations, and say what you measure.
4. **Decision.** Team A's contract check fails because of a typo in the contract of team B, and team A wants to release an urgent repair. Who may do what?

## Common misconceptions

- **"We have OpenAPI, so the agreement is written down."** The *form* is written down. That `total_cents` means cents is only in the name.
- **"Adding is always harmless."** A new field usually is. A new *value* in an existing field isn't: it was in the table, with a reminder to a customer who had already paid.
- **"Contract tests replace end-to-end tests."** They replace the many that only checked whether two services understand each other. A few remain.
- **"Consumer-driven means the consumer decides."** It decides what's *checked*. What's offered is a conversation.

## Interview perspective

"How do you change an API without breaking others?" Weak answers say "versioning" and stop there. Strong answers distinguish form and meaning, know that a new enum value is a breaking change for many consumers, and ask how one finds out *who uses what*. The question about the version that's in production right now, and about the rollback, shows that you've done it before.

## Solution to the prediction

(1) **11** of 13 break something. (2) The comparison of schemas misses **4** and raises **one** false alarm. Contracts miss 2, and with known examples 1. (3) Yes: the lines in another order. Nobody had promised the order, and nobody knew that somebody relied on it.

## Summary

Two green test suites say nothing about the agreement between them. A comparison of schemas is cheap, needs no knowledge about consumers, and only sees the form. Contracts say who uses what, and with a known example, they also catch a change of meaning. What nobody has promised and somebody uses anyway slips through everything, so don't let it become a habit. And never give an old name a new meaning.

## Further reading

- [Pact documentation: Introduction](https://docs.pact.io/) (type: documentation). Read "consumer-driven" and then the page about `can-i-deploy`.
- [Breaking change rules](https://buf.build/docs/breaking/rules/) — Buf (type: documentation). Each rule with a reason. A good list of what "compatible" can mean.
- [Hyrum's Law](https://www.hyrumslaw.com/) — Hyrum Wright (type: article). One paragraph that you'll quote for the rest of your life.
