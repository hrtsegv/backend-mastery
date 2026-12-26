---
title: "Twelve euros instead of twelve fifty, and no error anywhere"
sidebar_label: Schema evolution
description: "Eight changes to an event, read by old and new programs, as JSON and as Protocol Buffers. Which ones are harmless, which ones fail loudly, and which ones are silently wrong. And how to rename a field that somebody unknown is reading."
---

# Twelve euros instead of twelve fifty, and no error anywhere

*This story is constructed. The effect is measured below.*

A team tidies up. The field `amount` in the event contained cents. That has confused everybody, so from today it contains euros. The change is tested, reviewed and announced in the chat.

Three other teams read the event. Two have seen the message. The third is the accounting department, whose program was written two years ago by somebody who has left. It has no errors in its log. It simply books €12 as 12 cents.

Four weeks later, they find out. The events of the old kind and of the new kind lie in the same topic. Nothing in them says which is which.

:::tip[Predict first]
Which of these changes makes an old program calculate with *wrong* values, without any error: adding a field, renaming a field, reusing the number of a deleted field, changing a number to a text? Decide for JSON and for Protocol Buffers separately.
:::

## Why events are harder than an API

If you change an HTTP interface, there are an old and a new version, and you can see in the logs who still uses the old one. With events, three things are different:

1. **You don't know who reads.** That was the point ([Chapter 1](./01-why-asynchronous.md)).
2. **The old ones stay.** A topic with a retention of one year contains the schemas of one year. A new program has to be able to read all of them if it starts from the beginning.
3. **Old and new exist at the same time.** During a deployment, old and new producers write, and old and new consumers read. In every combination.

This results in two directions, and the names are easy to mix up:

| | Who reads? | What? | When is it needed? |
|---|---|---|---|
| **Backward** compatible | the new program | old events | reading from the beginning, and a backlog |
| **Forward** compatible | the old program | new events | the producer is updated before the consumer |

If both are true, the order of deployment doesn't matter. This is called *full* compatibility. If you can only have one, it determines who has to be updated first: with backward compatibility the consumers, with forward compatibility the producers.

## Eight changes

`schemalab` changes an order `{id, customer, amount, status}` in eight ways and lets both programs read:

| Change | JSON: old program, new event | JSON: new program, old event | Protobuf: old program, new event | Protobuf: new program, old event |
|---|---|---|---|---|
| Add a field | fine | empty | fine | empty |
| Remove a field | empty | fine | empty | fine |
| Rename a field | empty | empty | **fine** | **fine** |
| Number becomes text | error | error | **empty** | **empty** |
| Cents become euros | **wrong** | **wrong** | **wrong** | **wrong** |
| Reuse the number of a deleted field | empty | empty | **wrong** | **wrong** |
| New value for the status | unknown value | fine | unknown value | fine |
| Add the new field, keep the old one | fine | empty | fine | empty |

Four results, from harmless to dangerous:

- **fine**
- **error**: unpleasant, but you notice it at once.
- **empty**: the field has its zero value. `amount = 0` is a valid amount. Whether somebody notices depends on the program.
- **wrong**: a plausible value with the wrong meaning. Nobody notices it.

**The two formats fail in different places.** JSON identifies a field by its **name**, Protocol Buffers by its **number**. So Protobuf can rename without any problem and JSON can't. But if somebody gives the number of a deleted field to a new one, the old program reads the *points* of a customer as an *amount*. That is why the documentation says that [field numbers must never be reused](https://protobuf.dev/programming-guides/proto3/), and there is a word for it: `reserved 3;`. The compiler then refuses it.

**Changing the type is an error in JSON, and silence in Protobuf.** The reader expects a number in field 3, finds a text, treats the field as unknown, and goes on with 0. **[Implementation detail]** That's how `google.golang.org/protobuf` 1.36 does it.

**No format helps against a change of meaning.** The type is right, the name is right, and the value is wrong. So this change is forbidden without exception. A new meaning needs a new name: `amount_cents`. If the unit had been in the name from the beginning, there would have been nothing to tidy up.

## The rules

1. **Only add optional fields.** With a value that is right for old events. "Empty means EUR" is a decision that has to be written down.
2. **Never change the meaning** of a field: not the unit, not the time zone, not what "customer" refers to.
3. **Never reuse a name or a number.**
4. **Only remove** what nobody reads any more. And first find out how you'd know.
5. **Readers must be able to deal with unknown things**: fields they don't know, and values they don't know.

The fifth rule applies to the statuses. `refunded` is new. What does an old program do with it? A `switch` without `default` does nothing, silently. It should do something *conscious*: put the event aside, raise an alarm, or skip it, depending on what it's about. And a producer that adds a value should treat it like a change that breaks something.

### Passing on what you don't know

A program reads an event, changes the status, and sends it on. It was built with the old schema, and the event contains a new field `currency`. In the experiment, the field **is lost** with JSON and a Go struct. It **survives** with Protocol Buffers, which keeps unknown fields.

This matters for every service in the middle of a chain. In Go, for JSON: keep the original (`json.RawMessage`) and change only what you want to change, or put the content into an envelope that you don't touch.

## Renaming a field in use

It works exactly like in the database ([Module 8](../08-databases/13-operations.md#changing-a-table-in-use)): expand first, then contract.

1. **Add** `amount_cents`, and keep on writing `amount`. (The last line of the table.)
2. **Consumers move over**, one by one. For old events, they use `amount` if `amount_cents` is missing.
3. **Check that nobody uses `amount` any more.** This is the hard step.
4. **Remove** `amount`, and block its name and number forever.

Between 1 and 4, there are often months. The third step can't be done from the broker: it knows who reads the topic, but not which fields. What helps: a list of consumers with owners, a date, and a test in which you leave out the field for a few minutes in a test environment and see who complains.

If the retention is a year and new consumers read from the beginning, the program needs the code for the old form for a year too. This translation of old events when reading is called **upcasting**: a function from version 1 to version 2, in one place, so that the rest of the program only knows the newest form.

### When it can't be compatible

A new topic: `orders.v2`. For a while, the producer writes to both. Now you have two sources that can differ, so use one transaction or an outbox ([Chapter 10](./10-outbox-and-cdc.md)). Consumers have to change over without gaps or duplicates: the ID of the event must be the same in both. It's expensive, and that's good, because otherwise it would be done too often.

## Who checks it?

Rules in a document are broken on a Friday. A machine has to check them, and there are two places for it.

**In the build.** The schemas are in a repository, and a check compares the new version with the previous one. `buf breaking` does this for Protocol Buffers. The mistake is noticed before it's merged. For most teams, this is the best first step, and it needs no server.

**In a registry.** A server knows all versions of a schema. The producer registers its schema, and the registry refuses it if it isn't compatible. In the message there is only a short ID, and the consumer uses it to get the schema with which the event was *written*. The [Schema Registry from Confluent](https://docs.confluent.io/platform/current/schema-registry/fundamentals/schema-evolution.html) checks for backward compatibility by default, and only against the *last* version. If your consumers read from the beginning, you need the variant that checks against all of them (`BACKWARD_TRANSITIVE`).

**[Guaranteed]** Avro *needs* this. Its data contain no names and no numbers, only values one after the other. A reader must know the schema of the writer, or it can't read anything. In exchange, the format is small, and there are defined rules for how the two schemas are matched, with default values from the reader's schema ([specification](https://avro.apache.org/docs/1.12.0/specification/)).

| | JSON | Protocol Buffers | Avro |
|---|---|---|---|
| Identifies a field by | name | number | position, with the writer's schema |
| Readable without a schema | yes | hardly | no |
| Rename | breaks | harmless | with an alias |
| Size of the example event | 75 bytes | 18 bytes | not measured |
| Unknown fields when passing on | lost with structs | kept | lost |
| Suits | few events, many languages, debugging | many events, services with generated code | large amounts of data with a registry |

The size matters less than it seems: with batches and compression, much of the difference disappears ([Chapter 3](./03-the-log.md)). The rules matter more than the format. A team without rules breaks its consumers with any of them.

## The envelope

Regardless of the format, some things belong to every event, in the same place, so that infrastructure can use them without knowing the content:

```json
{
  "id": "01JG0Z…",
  "type": "order.placed",
  "version": 3,
  "occurred_at": "2026-12-26T10:15:00Z",
  "subject": "order/4711",
  "subject_version": 7,
  "trace": "00-4bf9…",
  "data": { }
}
```

`id` recognizes repetitions. `occurred_at` is the time when it happened, not when it was sent ([Chapter 13](./13-stream-processing.md)). `subject_version` recognizes gaps and overtaking ([Chapter 8](./08-retries-and-dead-letters.md)). There is a standard for such envelopes, [CloudEvents](https://cloudevents.io/). It's useful if events leave your company.

## What breaks this design?

- **The database schema as an event.** Whoever publishes each row of a table makes every `ALTER TABLE` a change for strangers.
- **"Optional" for everything.** All rules are kept, and nobody knows what is really always there. Say which fields a producer *always* fills.
- **The test uses only new events.** The old ones, which have been in the topic for ten months, are first read when somebody rebuilds something. Keep examples of every version in the repository, and read them in a test.
- **The registry is down.** Can the producer still write? Clients remember the schemas they know, but a newly started instance knows nothing.
- **A time without a time zone, an amount without a currency.** They aren't missing on the first day, but when the first customer comes from abroad.
- **Deleting personal data.** Somebody has the right to be deleted, and their name is in a log that can't be changed. See [Chapter 11](./11-event-sourcing-and-cqrs.md#deleting-somebody).

## Experiment

```bash
cd projects/labs
go run ./14-messaging/schemalab      # 1 second, no server needed
```

Add three more changes and predict the four results for each: `int64` becomes `int32` for an amount of 3 billion, a field is moved to another position in the struct, a single value becomes a list. Then make the JSON reader strict with `DisallowUnknownFields`. Which "fine" becomes an error? When would you want this?

## Exercises

1. **By hand.** Producer and consumer are deployed independently of each other. You want to *remove* a field. Who goes first? And if you *add* a field that the consumer needs?
2. **Code review.** A pull request in a `.proto` file: `- string coupon = 6;` and `+ int64 discount_cents = 6;`. What happens to consumers that aren't updated? What is missing?
3. **Design.** An event contains `name` ("Ana Silva"). From now on, first and last name are needed separately. There are eleven consumers in five teams, and the retention is 90 days. Write the plan with all steps and the condition for each.
4. **Production.** Take your most important topic. Who reads it? Can you answer within ten minutes? Which test would fail if somebody changed the unit of a field?

## Common misconceptions

- **"Protobuf is compatible, so we're safe."** Only if you follow its rules. Reused numbers and changed types cause no error at all.
- **"JSON has no schema."** It has one. It's just not written down, and is spread over all programs that read it.
- **"We have a version field, so we can change everything."** A version field tells the old program *that* it can't read the event. It still can't.
- **"Compatible means correct."** The registry checks names, numbers and types. It knows nothing about cents and euros.

## Interview perspective

"You have to rename a field in an event that ten services read." Weak answer: a new version and an announcement. Strong answer: both fields at the same time, consumers move over, check, remove, block the name. Say aloud what the difficult part is: finding out who still reads the old one. If you explain backward and forward by the order of deployment instead of by the definition, one notices that you've done it. A good addition is the silent case: a changed unit, which no tool finds.

## Solution to the prediction

- **Adding a field:** harmless in both.
- **Renaming:** in JSON, the old program finds nothing and calculates with 0. With Protocol Buffers, everything is right, because only the number counts.
- **Reusing a number:** wrong values without an error with Protocol Buffers. In JSON there are no numbers, and the field is simply missing.
- **Number to text:** an error in JSON. With Protocol Buffers no error, and the value is 0.

The most dangerous change isn't in the list: another unit under the same name. It is wrong in both formats, in both directions, without an error.

## Summary

Events are read by unknown programs, for a long time, and old and new forms exist at the same time. Backward compatible means that new programs read old events, forward compatible that old programs read new ones. JSON identifies fields by name, Protocol Buffers by number, and so they fail in different places: loudly, with an empty value, or with a wrong one. Only add optional fields, never change a meaning, never reuse names and numbers, and let readers deal with unknown things. Renaming works in steps: add, move over, check, remove. A check in the build or a registry enforces the rules, but neither of them recognizes a changed unit.

## Further reading

- [Schema evolution and compatibility](https://docs.confluent.io/platform/current/schema-registry/fundamentals/schema-evolution.html) — Confluent (type: documentation). All compatibility modes, with a table of who has to be updated first.
- [Language guide (proto 3): updating a message type](https://protobuf.dev/programming-guides/proto3/) — Protocol Buffers (type: documentation). Which changes are safe on the wire, and what happens when a number is reused.
- [Avro specification: schema resolution](https://avro.apache.org/docs/1.12.0/specification/) — Apache Avro (type: specification). How the schemas of writer and reader are matched.
