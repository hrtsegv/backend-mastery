---
title: "All tests were green, because every test asked for its own invoice"
sidebar_label: Authorization
description: "Twelve forgotten permission checks in a small API: ordinary tests find none, a second user finds five, one swapped number six. Then the same with a data layer that knows who's asking, and row-level security in PostgreSQL: from 0.6 milliseconds to 5 seconds, and four ways around it."
---

# All tests were green, because every test asked for its own invoice

*This story is constructed. The numbers are measured below.*

The invoice API has 140 tests. Each creates a customer, logs in, creates an invoice, and reads it. All are green.

`GET /invoices/{id}` loads an invoice by its number. It doesn't ask whose it is. No test could notice this, because no test has ever asked for *somebody else's* invoice. The first who did was a customer.

In the OWASP list for APIs, this is number 1, under the name *broken object level authorization*. It isn't number 1 because it's difficult. It's number 1 because **a missing check looks exactly like a program that works.**

:::tip[Predict first]
A small API has twelve forgotten checks, planted one at a time: an invoice without an owner check, a list of numbers of which only the first is checked, an export that runs with too many rights, a role that can be changed by its owner, and so on. How many of the twelve does (a) a complete set of function tests find, (b) replaying all requests as another customer, (c) the same with one number swapped? And if the data layer only returns rows of the user's own customer: how many of the twelve remain?
:::

## Twelve forgotten checks

`authzlab` builds each of these into the API, one at a time, and lets seven kinds of tests look for it:

| Forgotten | Functions | Other user | Number swapped | Smaller role | Special |
|---|:-:|:-:|:-:|:-:|:-:|
| Invoice without looking at the owner | · | ✓ | ✓ | · | · |
| List believes `?customer=` in the URL | · | ✓ | ✓ | · | · |
| `/customers/7/invoices/12` checks only the 7 | · | · | ✓ | · | · |
| List of numbers: only the first is checked | · | · | ✓ | · | · |
| Cached answer, without the user in the key | · | ✓ | · | · | · |
| Export with the worker's rights | · | ✓ | ✓ | · | · |
| 403 for foreign, 404 for unknown numbers | · | · | ✓ | · | · |
| Search counts everybody's hits | · | · | · | · | ✓ |
| `PATCH /me` writes every field, also the role | · | · | · | · | ✓ |
| Who may only read can also pay | · | · | · | ✓ | · |
| "Delete" is only missing in the interface | · | · | · | ✓ | · |
| Admin page is only missing in the menu | · | ✓ | · | ✓ | · |
| **Found, of 12** | **0** | **5** | **6** | **3** | **2** |

**Function tests find nothing at all.** They ask whether those who may, can. Permissions are the other half: whether those who may not, can't. You have to ask for it separately.

The good news: the next three columns can be *generated*. You need a recording of ordinary requests, and two customers:

- **As somebody else:** Bob sends exactly what Alice has sent. If something of Alice's comes back, or changes, the test fails.
- **One number swapped:** Bob sends *his own* requests, with one of the numbers from Alice. This finds the nested and the forgotten second number, which the simple exchange doesn't.
- **Smaller role:** somebody who may only read sends everything.

For the three columns together, the lab needs 50 lines, for the whole API, and a new endpoint is covered as soon as it's in the recording. They find 10 of 12.

The other two need thinking. "Search counts everybody's hits" gives away no text, only a number, and sometimes that's enough ("does this company have an open invoice?"). And `PATCH /me` is *mass assignment*: the JSON is decoded straight into the database's struct, and whoever adds `"role": "admin"` is an admin. The remedy is a type of its own for the input, which only contains what may be changed.

## Three questions, and three places

Every permission check consists of three parts: **who** wants to do **what** with **which object**? The order of places where people put it:

1. **In the gateway.** It knows who, and perhaps what. It has never seen the object. Good for "only employees", useless for "only the own invoice".
2. **In the handler.** It knows all three. It also has to think of it, in each of 140 handlers.
3. **In the data layer.** It gets the user with *every* query and only returns what they may see. Forgetting isn't possible any more, or at least it has to be written down.

What does the third place bring? The same twelve errors, the same tests, but now the function for reading rows only returns rows of the user's customer. Everything that's still found is still possible:

> From **12** to **6**. The cached answer, the export, the own role, paying and deleting as a reader, and the admin page are left.

Six disappear without anybody having repaired them, among them all the famous ones. Those that are left have a different nature: they're about *what* (roles), or they go around the data layer (the cache, the worker with its own rights).

```go
// Rows can't be read without saying who's asking.
type Store struct{ db *pgxpool.Pool }

func (s Store) For(u User) Scoped { return Scoped{s.db, u} }

func (s Scoped) Invoice(ctx context.Context, id int64) (Invoice, error) {
	// not found and not allowed are the same answer
	return one[Invoice](s.db.Query(ctx,
		`SELECT … FROM invoices
		 WHERE id = $1 AND customer = $2`,
		id, s.user.Customer))
}
```

The type does the work. There's no `Store.Invoice(id)`. Whoever needs one (a nightly job) calls `s.Everything("nightly report")`, and that can be found with `grep`.

## Let the database do it?

PostgreSQL can add the condition itself (*row-level security*, RLS). A policy is attached to the table, and applies to every query, whatever the program has forgotten:

```sql
ALTER TABLE invoices ENABLE ROW LEVEL SECURITY;
CREATE POLICY own ON invoices
  USING (customer = current_setting('app.customer')::int);
```

At the start of each request, the program sets `app.customer` in the transaction. `rlslab` measures this with a million invoices of 1,000 customers:

| | 50 newest | Sum | Text begins with … |
|---|---:|---:|---:|
| No policy, `WHERE customer = 7` | 0.25 ms | 0.6 ms | 0.5 ms |
| Policy: compared with a setting | 0.12 ms | 0.6 ms | 0.6 ms |
| Policy: subquery on the memberships | 6.5 ms | 80 ms | 81 ms |
| Policy: a function with a query in it | 259 ms | **5.2 s** | **5.3 s** |
| … the function, and `WHERE customer = 7` | 0.5 ms | 6.6 ms | 6.5 ms |

**The same protection costs nothing, or 8,600 times as much, depending on how it's written.** In the first case, PostgreSQL can use the index on `customer`. A function is a black box: it has to be called for every one of a million rows. The subquery is run only once, but the planner no longer looks up single customers in the index and reads the whole table.

So look up the memberships *once* at the start of the request, put the result into the setting, and compare with that. It also works with several customers: `customer = ANY (string_to_array(current_setting('app.customers'), ',')::int[])` uses the index as well.

### Four ways around it

| Who asks for invoices of customer 8, with 7 allowed? | Sees |
|---|---:|
| The service's own role | 0 |
| A superuser | **1,000** |
| The owner of the table | **1,000** |
| The owner, with `FORCE ROW LEVEL SECURITY` | 0 |
| Through a view that a superuser has created | **1,000** |
| The same view, with `security_invoker` | 0 |
| The next request, after `SET app.customer = '8'` | **1,000** |

**The owner of a table isn't bound by its policies [Guaranteed].** In many projects, the program creates its tables itself with a migration, so it *is* the owner, and then RLS is switched on and does nothing. Use two roles: one that owns the tables and migrates, and one for the service.

The last row is the connection pool. `SET` applies to the *connection*, and the next request gets the same one. If it forgets to set its own value, it reads with the previous customer's rights. `SELECT set_config('app.customer', $1, true)` applies only to the transaction. Whoever forgets it then gets an error, and that's what you want.

And there's one leak that no policy closes: unique constraints apply to all rows. If customer 7 adds invoice number `R-8` and gets "duplicate key", they know that it exists. Make it unique per customer: `UNIQUE (customer, number)`.

**[Common practice]** RLS as the *second* line, behind a data layer that knows the user. For systems with many tenants and a few simple rules, it's excellent. For rules such as "may see it because they're in a group that this folder was shared with", it's too slow, or too hard to read.

## Models: which question do your rules ask?

| Model | A rule looks like | Good for | Trouble starts when |
|---|---|---|---|
| **RBAC**, roles | clerks may pay | employees, admin tools | "clerk" gets exceptions: 400 roles for 300 people |
| **ABAC**, attributes | may pay if amount < 1,000 and own region | conditions with amount, time, place | nobody can say any more *who* may pay |
| **ReBAC**, relations | may read, because in a team that owns the folder that it's in | sharing, folders, teams | every check is a search in a graph |

Most systems need roles *within* a customer, plus the owner check. That's two columns and an `if`. Start there.

**A policy engine** (OPA with Rego, Cedar) moves the rules out of the code into files of their own. It's worth it if several services share the rules, if they change without a deployment, or if somebody else has to read them. The price: the engine only decides about what you *give* it. Loading the data (who owns invoice 12?) remains your job, and that's where the mistakes happen.

### Zanzibar, and the new enemy

Google stores permissions for Drive, YouTube, Photos and others in one system, [Zanzibar](https://research.google/pubs/zanzibar-googles-consistent-global-authorization-system/). It keeps small facts: `folder:plans#viewer@group:sales#member` means "members of sales may view the folder plans". A check searches for a path through such facts. The paper names more than two trillion of them and millions of checks per second.

The interesting problem in it is one of time. Alice removes Bob from a folder, and *then* puts a new document into it. If the check runs on a copy of the data that's a few seconds old, Bob still sees the folder, and the new document. The paper calls this the **new enemy problem**. The answer is a token ("zookie") that's stored with the document: "check with data that's at least as new as this". You know the idea from [Module 12](../12-replication-and-consistency/index.md), as *read your own writes*.

You have the same problem without Google's size: permissions in a cache for five minutes ([Module 9](../09-caching/04-invalidation.md)). Decide for each permission how long "no longer" may take.

## The confused deputy

Back to the export. The customer sends `POST /exports?customer=8`. The API checks: logged in, and may export. It puts a job into the queue. The worker takes it out, and reads the data *with its own rights*, and it may read everything.

That's called a **confused deputy**: somebody with many rights does something for somebody with few, and uses the wrong ones. Services do this all day long. It's in every worker, every webhook ([Chapter 9](./09-ssrf.md)), and every "internal" API.

Two remedies:

- **Pass on whose behalf it is,** in the job itself, and check at the moment of *doing it*: `job{customer: 8, for: "user 7"}`. The rights may have changed since it was put into the queue.
- **Pass on the right, not the name.** Give the worker something that only opens this one export: a signed URL, a token for one object. It can't be confused about something it doesn't have.

## What breaks this design?

- **404 or 403?** For a foreign object: the same 404 as for an unknown one, the same text, and about the same time. Within a company, 403 is friendlier, if the existence isn't a secret.
- **Random IDs as protection.** UUIDs make guessing impossible. They don't help against numbers that are in a forwarded mail, in a log, or in another answer. Use them, and check anyway.
- **The new endpoint.** The checks are in 139 handlers. Make the default "no": a route without a declared permission doesn't start, or a test counts them.
- **The admin.** An account that may do everything, used by eight people, to look at tickets. Impersonation ("act as customer 7") needs its own right, a limit in time, and an entry in the audit log ([Chapter 13](./13-when-it-happens.md)).

## Experiment

```bash
cd projects/labs
go run ./19-security/authzlab    # one second
go run ./19-security/rlslab      # 25 seconds, needs Docker
```

1. Add a 13th error to `authzlab`: `GET /invoices/{id}/history` shows all versions, including those from before the invoice was moved to another customer. Which of the seven tests finds it?
2. The data layer in section 2 gets the user from the caller. What happens to the cached answer if the cache is *below* the data layer? Try it.
3. In `rlslab`, declare the function `LEAKPROOF`, or write it in SQL rather than PL/pgSQL. Predict the three times first. What does the plan say?

## Exercises

1. **Review.** `UPDATE invoices SET status = 'paid' WHERE id = $1`, after a separate `SELECT` that has checked the owner. What can happen between the two? Write it as one statement.
2. **Design.** A document tool: people, teams, folders within folders, sharing by link. Write the facts in Zanzibar's form for one example. How many lookups does the check of a document in the fifth folder take?
3. **Calculation.** 3,000 checks per request (a list with rights per row), 0.4 ms per call to the permission service. How long does it take one after the other? Which *form of the question* would you ask instead?
4. **Test.** Write the test "as somebody else" for an API that you know. How do you get the recording, and which requests can't be replayed?

## Common misconceptions

- **"It's not linked anywhere, so nobody finds it."** Browsers have developer tools, and scripts have a loop.
- **"We check in the frontend."** You hide it in the frontend.
- **"The gateway does authorization."** It checks whether somebody may enter the building.
- **"RLS makes it secure."** If the service isn't the owner, the pool forgets nothing, the views are set, and the workers have their own role.

## Interview perspective

If a design question contains tenants, say without being asked how you keep them apart: "the data layer takes the user, there's no function without one, and a test replays all requests as another customer". That's concrete, and it can be checked. For "how would you do permissions like in Google Docs?", start with relations instead of roles, then bring up the new enemy problem. It shows that you've thought about time, not only about the data model.

## Solution to the prediction

(a) **0**, (b) **5**, (c) **6**; both together with the smaller role 10, and all seven kinds 12. With the data layer, **6** of the 12 remain.

## Summary

A missing check is invisible to tests that only ask for what's allowed. Replay your requests as another customer, with one number swapped, and with a smaller role: that can be generated, and it finds most. Put the owner check where it can't be forgotten, into the data layer, with the user as a parameter. Row-level security is a good second line if the policy compares simple values and the service isn't the owner. And watch the helpers: workers, exports and webhooks act with their own rights for somebody else.

## Further reading

- [OWASP API Security Top 10 (2023)](https://owasp.org/API-Security/editions/2023/en/0x11-t10/) (type: list). Numbers 1, 3 and 5 are this chapter.
- [Zanzibar: Google's Consistent, Global Authorization System](https://research.google/pubs/zanzibar-googles-consistent-global-authorization-system/) — Ruoming Pang and others, 2019 (type: paper). Sections 2.2 and 2.4 for the model and the new enemy.
- [PostgreSQL: Row Security Policies](https://www.postgresql.org/docs/18/ddl-rowsecurity.html) (type: documentation). Also read the part on covert channels.
