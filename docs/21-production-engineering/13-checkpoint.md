---
title: "Checkpoint: the canary said yes"
sidebar_label: Checkpoint
description: "Attempt-first review of Module 21: judge eight statements, work through a release that passed every check and then lost customers for two hours, plan a schema change from one phone number to several, find ten mistakes in a deployment, calculate four numbers, and answer the wish for a freeze."
---

# Checkpoint: the canary said yes

Set aside 180 minutes, or two evenings. Part A is about single statements, Part B is a release that went wrong, Part C a schema change that you plan completely, Part D a review, Part E calculations, and Part F a decision. Write down your answers before you open a solution.

:::warning[Attempt first]
In Part B, write down *which request fails, and why* before you think about repairs. In Part C, each step needs a way back, or the words "from here on, there's none". "We test it carefully" isn't an answer.
:::

Parts B and C exist as a program. `wronglab` plays the afternoon with real JSON, and it carries out the plan on a real PostgreSQL. Both solutions are in its source, so don't open it before you're done.

## Part A: eight statements (25 minutes)

For each: right, wrong, or half right? And what's the *one* sentence that explains it?

1. "Kubernetes says `successfully rolled out`. So the new version works."
2. "We've only added an optional field. Old and new can run next to each other without a problem."
3. "`ADD COLUMN … NOT NULL DEFAULT 0` takes milliseconds, even with 200 million rows. So we can run it at any time."
4. "After SIGTERM, our service goes on accepting requests for five seconds, as if nothing had happened. That's how it should be."
5. "The database password was changed ten minutes ago, and there are no errors. So all services have the new one."
6. "If an autoscaler has several signals, it takes the one that asks for the most instances. So a second signal can only help."
7. "Our three nodes are in three zones, and the backup is in another region. So we can lose the region and start again there."
8. "If we release every change alone instead of twenty together, we'll still have just as many faulty changes as before."

<details>
<summary>Solution to Part A</summary>

1. **Wrong.** It means that enough instances were *ready* for long enough. Kubernetes sees processes, not answers ([Chapter 2](./02-deployment-strategies.md#what-kubernetes-does-of-this)).
2. **Wrong.** If the old version reads a whole object and writes it back, the field that it doesn't know is gone ([Chapter 3](./03-compatibility.md#a-third-system)).
3. **Half right.** Since PostgreSQL 11, it does take milliseconds. But it needs the strongest lock for that moment, and if a long query is in its way, everybody waits behind it. So: `lock_timeout`, and try again ([Chapter 4](./04-online-migrations.md)).
4. **Right.** For about a second, others still send requests to this address. Whoever stops at once refuses them ([Chapter 6](./06-graceful-shutdown.md#two-clocks-start-at-the-same-moment)).
5. **Wrong.** Open connections aren't asked for the new password. Look again after one connection life, with pgx an hour ([Chapter 8](./08-secrets-and-certificates.md#a-new-password-for-the-database)).
6. **Half right.** It does take the largest. But if the database is slow, more instances make it slower. In the lab, a second signal raised the failed requests from 21 to 29% ([Chapter 9](./09-capacity-and-cost.md#what-does-the-signal-measure)).
7. **Wrong**, or at least not shown. Where's the key of the backup? Where are the images, and the login of the people who do it ([Chapter 10](./10-several-regions.md#where-is-it-really))?
8. **Right.** Small releases don't make mistakes rarer. They make them cheaper: you know at once which change it was, and 19 good ones don't go back with it ([Chapter 11](./11-operational-maturity.md#what-do-small-releases-change)).

</details>

## Part B: a good release (50 minutes)

A shop has two services from two teams. `cart` manages the shopping carts, and `checkout` turns a cart into an order. Both read the same store: one JSON object per cart, kept for seven days. 7% of the carts contain a discount.

Until now, a discount was a number: percent. From version 119 of `cart` on, there are also discounts in euros. From the pull request:

```go
 type Cart struct {
     Items    int      `json:"items"`
-    Discount int      `json:"discount"`
+    Discount Discount `json:"discount,omitzero"`
 }

+// A discount is {"kind":"percent","value":10} now. This also reads
+// the old number, so carts from before the release still work.
+func (d *Discount) UnmarshalJSON(b []byte) error { … }
```

A reviewer has written: "Nice, you thought of the old carts!"

The pipeline sends 5% of the traffic to version 119 for 30 minutes. It continues if 119 doesn't have more than 1.5 times the errors of 118. Then come 25% for 10 minutes, and 100%. The share of failed requests on this afternoon (the last line shows how it went on when nobody did anything more):

| Time | Share of 119 | `cart` 118 | `cart` 119 | `checkout` 57 |
|---|---:|---:|---:|---:|
| 13:30–14:00 | 0% | 0.1% | – | 0.1% |
| 14:00–14:30 | 5% | 0.9% | 0.0% | 1.2% |
| 14:30–14:40 | 25% | 3.3% | 0.1% | 4.4% |
| 14:40–15:10 | 100% | – | 0.1% | 18.6% |
| 15:10–15:40 | 100% | – | 0.1% | 20.6% |
| 15:40–16:00 | 100% | – | 0.1% | 20.0% |
| 16:05–16:35 | 0% | 1.4% | – | 0.0% |

```text
14:30  pipeline   canary passed: 119 has 0.0%, 118 has 0.9%. Now 25%
14:40  pipeline   119 at 100%
14:52  checkout   19% errors. No alarm: since November, the limit is
                  25%, because it was "too noisy"
15:48  support    11 customers with a discount code can't pay
15:55  checkout   "Our last release was 9 days ago. It's not us"
16:01  on call    sees the release of cart
16:03  cart       back to 118
16:06  chat       "checkout is at 0.0%. Solved."
16:20  support    "My shopping cart doesn't open any more" (2 customers)

cart-118-7f  GET /cart/83121  500
  json: cannot unmarshal object into Go struct field Cart.discount
  of type int
```

1. Explain the numbers: 118 rises from 0.1 to 0.9%. `checkout` rises to 4.4 and then to 20%, although only 7% of the carts have a discount. After the way back, `checkout` is fine, and 118 isn't.
2. The canary compared correctly. Which number was the warning, and which comparison would have seen it?
3. Go back to 16:06. You read "Solved", don't believe it, and look into the log of `cart`. There are five ways on. Put them in order, by the number of customers who give up until 19:00:
   - (A) stay with 118 and wait until these carts are gone
   - (B) stay with 118 and delete the carts that it can't read (needs 8 minutes)
   - (C) stay with 118 and convert these carts back into the old form (14 minutes)
   - (D) forward to 119 again (4 minutes)
   - (E) forward to 119, and as soon as possible a new version of `checkout` that reads both (39 minutes)

   And which one do you take? It doesn't have to be the first.
4. How should this change have been released? Write down the releases of *both* services in order.
5. Name three changes to the process. For each, say what it would have changed on *this* afternoon.

<details>
<summary>Hint for task 1</summary>

Follow one cart with a discount. Who has written it last, and who reads it next? And what does a customer do when a request fails?

</details>

<details>
<summary>Solution to Part B</summary>

**1. What happened.** 119 reads both forms, and writes the new one *at once*. Its author thought of old carts for the new version, but not of new carts for the old one. And there are two old readers: `cart` 118, and `checkout`, which nobody mentioned.

- **0.1 to 0.9%:** each time 119 changes a cart with a discount, this cart becomes unreadable for 118. With the next click, the customer probably lands on 118 again. So the *old* version gets the errors that the new one causes.
- **4.4 and 20%:** `checkout` sees all carts, and at 100%, every cart with a discount that has been changed is in the new form. That's 7% of the customers. But a customer whose request fails tries it three times. Of 100 customers, 93 send one request, and 7 send three. That's 21 failures in 114 *requests*, about a fifth.
- **After the way back:** the affected customers have mostly given up, and new carts have the old form again. So `checkout` looks healthy. But 2,545 carts in the new form are still lying in the store, for up to seven days. Whoever comes back to theirs gets an error in `cart`, and never reaches `checkout`.

**2. The warning** was the 0.9% *of the old version*. It had 0.1% half an hour before. The rule "new isn't worse than old" is even *more* satisfied if the new one harms the old one. So a canary needs two comparisons: new against old, and **old against itself before the release**. And it has to look at the neighbors as well: `checkout` had 1.2% instead of 0.1%.

**3. The order**, measured with `wronglab`:

| Way | Customers who give up, 16:06 to 19:00 | |
|---|---:|---|
| (B) delete | 48 | and 2,545 carts are empty |
| **(C) convert back** | **85** | nobody loses anything |
| (A) wait | 640 | and it goes on for days |
| (E) 119, and a new `checkout` | 686 | all of them before the new `checkout` is there |
| (D) forward to 119 | 3,386 | `checkout` fails again as before |

(B) has the smallest number, and it's still wrong: it turns an error into a loss that can't be repaired. **(C) is right.** The data is in a form that every version can read, as before the release, and you have time.

But the conversion is a script that writes into production, under pressure ([Chapter 7](./07-rollbacks.md#a-script-is-a-deployment)). So: save these carts first, try 100, look at them, then the rest. And change a cart only if it's still the same as when you read it, because its owner may be clicking right now. Discounts in euros can't be converted. There are hardly any after two hours, but count them.

Have you thought of a sixth way, a version of `cart` that reads both forms and writes the old one? That's right too, and it's the first release in the next answer. It just takes longer than 14 minutes.

In the first five minutes, you say two sentences. To the chat: "Not solved. New orders work, about 2,500 existing carts don't open. We're converting them, next message at 16:35." To support: "Please don't delete anything. If a customer is in a hurry, a new cart works."

**4. The right order.** Two readers, one writer:

| | `cart` | `checkout` | Way back |
|---|---|---|---|
| 1 | **reads** both, writes the old form | | any time |
| 2 | | **reads** both | any time |
| 3 | **writes** the new form, behind a switch, first for 1% | | switch off. 1 and 2 can read the new carts |
| 4 | discounts in euros, behind a second switch | | second switch off. But no longer to release 1: the old form has no place for euros |
| 5, after 7 days | no longer reads the old form | the same | release 4 |

It doesn't matter whether 1 or 2 comes first. What matters is that *all* readers can do it before anybody writes. In the lab, steps 1 to 3 lose no customer at all.

**5. The process.** Everything measured for the whole day, with the carts converted 17 minutes after the way back:

| Change | Way back at | Customers lost |
|---|---:|---:|
| As it was | 16:03 | 1,870 |
| `checkout` has an alarm at 5% | 14:52 | 507 |
| The canary also compares the old version with before | 14:10 | 33 |
| A test with old and new together, so that release 1 comes first | – | 0 |

- **The N−1 test** from [Chapter 3](./03-compatibility.md#the-test) would have failed within the first few dozen carts. It needs `checkout` in it, and that's the hard part: the format belongs to two teams, so it needs a [contract](../18-testing/04-contracts.md).
- **The second comparison** costs a few lines.
- **The alarm.** It was noisy, so somebody made it deaf, and nobody looked for the cause of the noise. If a quarter of all orders may fail, the limit protects nobody.

What *doesn't* belong here: "reviewers have to be more careful". The reviewer had even thought about compatibility. Just in one direction.

**And one more thing:** who owns the format of a cart? If two services read the same store directly, then the JSON is an interface, without an owner, without a version, and without a list of its readers.

</details>

## Part C: from one number to several (50 minutes)

A customer has *one* phone number. In future, they should be able to have several, one of which is the main number.

```sql
CREATE TABLE customers (
  id    bigint PRIMARY KEY,
  name  text NOT NULL,
  phone text              -- 10% have none
);
```

What you know:

- 240 million customers. PostgreSQL 18, one replica, 60 GB free on the disk.
- 700 changes of a phone number per second at the peak, in `accounts`, which has 30 instances and releases daily.
- `support` is another team's program. It reads `customers.phone` directly, never writes it, and releases once a month.
- The export for the analysts reads the database's log ([CDC](../14-messaging/10-outbox-and-cdc.md)).
- A test on a copy: a job creates the new rows for 40,000 customers per second without disturbing anybody.

1. **The new table.** Write the `CREATE TABLE`, with all rules. When do you create the indexes, and why then? Which statement here can hurt, although the table is empty?
2. **The job.** It copies the existing numbers after the new version, which writes both, is running everywhere. Here are three ideas for one piece of 5,000 customers. Each is better than the one before, and **none is complete**. For each, write down an order of events after which `phones` is wrong.

   ```sql
   -- (a)
   INSERT INTO phones (customer, number, main)
   SELECT id, phone, true FROM customers
   WHERE id > $1 AND id <= $2 AND phone IS NOT NULL
   ON CONFLICT (customer) WHERE main DO NOTHING;

   -- (b) the same, but instead of DO NOTHING:
   DO UPDATE SET number = excluded.number
   WHERE phones.number IS DISTINCT FROM excluded.number;

   -- (c) in one transaction: first this, then (b)
   SELECT FROM customers WHERE id > $1 AND id <= $2
   ORDER BY id FOR NO KEY UPDATE;
   ```

3. **The plan.** All steps from the first to the last, as a table: step, what has to be true before it, way back.
4. **The numbers.** How long does the job run? Is there enough space on the disk, if the new table with its indexes takes about 150 bytes per customer? What else do you look at while it's running?
5. **The point of no return.** After which step can you no longer go back by one release? By two? And what changes when the first customer has entered a second number?

<details>
<summary>Hint for task 2</summary>

For (a), think of the rollout: a new instance writes both, and a second later, an *old* one changes the same customer. For (b), think of the moment at which the statement *begins*. Which version of `customers` does it see, and what may happen until it writes? For (c), remember that 10% of the customers have no number, and that somebody may remove theirs.

</details>

<details>
<summary>Solution to Part C</summary>

**1. The table.**

```sql
SET lock_timeout = '2s';
CREATE TABLE phones (
  id       bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  customer bigint NOT NULL REFERENCES customers,
  number   text NOT NULL,
  main     boolean NOT NULL
);
CREATE UNIQUE INDEX one_main_number ON phones (customer) WHERE main;
CREATE INDEX ON phones (customer);
```

All rules come now, because on an empty table, they cost nothing. Later, each index would need `CONCURRENTLY`, and each rule a `NOT VALID`. What can hurt is the word `REFERENCES`: it needs a lock on `customers` that excludes all changes. So it waits for every long transaction that has changed something there, and all new changes wait behind it ([Chapter 4](./04-online-migrations.md#what-a-machine-can-check)).

**2. The job.** `wronglab` tried it with 100,000 customers, 400 changes per second and a rollout of six seconds:

| Job | Wrong rows afterwards, three runs |
|---|---:|
| (a) insert what's missing | 20, 18, 17 |
| (b) insert, and correct what differs | 17, 9, 11 |
| (c) lock, then (b) | 0, 5, 3 |
| (c), and delete what was removed | **0, 0, 0** |

**(a)** During the rollout, a new instance writes number 1 into both tables. A second later, an old instance changes it to number 2, only in `customers`. The job finds a row in `phones` and does nothing. It's the `IS NULL` from [Chapter 4](./04-online-migrations.md#seven-ways) in another form: *has somebody been here* instead of *is it right*.

**(b)** repairs that, and makes a new hole. The statement begins and sees number 1. While it's working on its 5,000 rows, a customer changes to number 2, in both tables, correctly. Then the job arrives at this row, sees that 2 isn't 1, and "corrects" it to the **old** value. In Chapter 4, the same condition was right, because both columns were in *one* row, and PostgreSQL reads a row again if somebody [has changed it](https://www.postgresql.org/docs/18/transaction-iso.html#XACT-READ-COMMITTED). Between two tables, nobody does that for you.

**(c)** locks the customers first. Whoever wants to change one of them waits for some milliseconds. Whoever was faster has already finished, and the second statement sees it. `FOR NO KEY UPDATE` is the same lock that a normal `UPDATE` takes. It doesn't disturb other tables that refer to `customers`.

And what's still missing? During the rollout, a new instance writes a number, and an old one *removes* it. An `INSERT` never sees this customer, because there's nothing to copy. So the job needs a third statement:

```sql
DELETE FROM phones p USING customers c
WHERE c.id = p.customer AND p.main AND c.phone IS NULL
  AND c.id > $1 AND c.id <= $2;
```

In the first run, (c) had 0 wrong rows as well. Whoever stops testing there has found out nothing about (c), only that this case is rare.

**3. The plan.**

| | Step | Before it | Way back |
|---|---|---|---|
| 1 | Create `phones` | | drop it |
| 2 | Release A: writes both in *one* transaction, reads the old one | | previous release. Then do 3 again |
| 3 | The complete job, in pieces | A runs on **all** instances | stop, continue later |
| 4 | Compare all customers, every day until 8 | | |
| 5 | Release B: reads `phones`, still writes both | 4 shows 0 for a week | A |
| 6 | `support` and the export switch to `phones` | the same | they still have the old column |
| 7 | The switch "several numbers", first for 1% | B runs everywhere | switch off (see 5.) |
| 8 | Release C: writes only `phones` | **6 is finished** | B. No longer A |
| 9 | `RENAME COLUMN phone TO phone_unused`, for a month | C runs everywhere, and one more release after it | rename it back |
| 10 | `DROP COLUMN` | the month was quiet | **none** |

Steps 1, 9 and 10 need a strong lock for some milliseconds, so they get a `lock_timeout` and another attempt.

`support` releases once a month, so the whole thing takes two to three months, and hardly any of that is work. If you don't want to wait: a trigger or a view for `support` would be possible, and it would be one more thing that somebody has to remove.

In the lab, steps 1 to 5 and 8 to 10 ran one after the other with 800 requests per second. **0 failed**. The p99 was 3 ms, and about 30 ms during the job.

**4. The numbers.** 240 million / 40,000 = 6,000 seconds, **1 hour and 40 minutes**. 240 million × 150 bytes = **36 GB**. That fits into 60 GB. But the job also writes the log, 390 bytes per customer in the lab, so **more than 90 GB** in total. It's normally removed again as you go, *unless the replica or the export falls behind*. Then it stays, and fills the disk. So watch three things: free space, the replica's lag, and how far the export has read. Stop automatically if one of them is over its limit.

**5. No return.** One release back works at each step until 10. After release C, two releases back doesn't work any more: A reads the old column, and nobody has updated that since. In the lab, it was wrong for about 1,600 customers after three seconds.

Could you run the job from step 3 again and then go back to A? **No, and that's the most dangerous idea in this plan.** The job copies from the old column into the new table. Before release C, the old column was right. Now it's the outdated one, and the job would replace good numbers with old ones. The way back to A needs a job in the *other* direction. So remove the job from the repository together with release C.

And the second number? If you go back to A or B with the switch off, customers see only their main number. The others are still in the table, *if* the old code is careful: A must delete only the *main* row when somebody removes their number, and never "all rows of this customer". Check this in the review of release **A**, when nobody is thinking of several numbers yet.

</details>

## Part D: review a deployment (20 minutes)

`orders` takes orders, and has run "without problems" for a year. Every release loses "a few" requests, and once a quarter, there's a larger outage. This is an excerpt from its configuration, and the end of its `main`. Find ten mistakes. For each: **which request fails, and when?**

```yaml
kind: Deployment
metadata: { name: orders }
spec:
  replicas: 3
  strategy:
    rollingUpdate: { maxSurge: 0, maxUnavailable: 2 }
  template:
    spec:
      terminationGracePeriodSeconds: 20
      containers:
        - name: orders
          image: registry.example/orders:latest
          command: ["sh", "-c", "/app/migrate up && /app/orders"]
          env:
            - name: LIMIT
              valueFrom: { configMapKeyRef: { name: orders, key: limit } }
            - name: DB_PASSWORD
              valueFrom: { secretKeyRef: { name: db, key: password } }
          readinessProbe: { httpGet: { path: /ready, port: 8080 } }
          livenessProbe:
            httpGet: { path: /health-with-database, port: 8080 }
            periodSeconds: 5
            failureThreshold: 2
          resources: { requests: { cpu: 100m }, limits: { cpu: "2" } }
---
kind: HorizontalPodAutoscaler
spec:
  minReplicas: 1
  maxReplicas: 100
  metrics:
    - type: Resource
      resource:
        name: cpu
        target: { type: Utilization, averageUtilization: 80 }
```

```go
db := connect(os.Getenv("DB_PASSWORD")) // a pool with 30 connections
defer db.Close()
srv := &http.Server{Addr: ":8080", Handler: routes(db)}
go srv.ListenAndServe()

stop := make(chan os.Signal, 1)
signal.Notify(stop, syscall.SIGTERM)
<-stop
ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
defer cancel()
srv.Shutdown(ctx)
```

<details>
<summary>Solution to Part D</summary>

| | Mistake | Which request fails, and when |
|---|---|---|
| 1 | `sh -c "… && …"` | The signal goes to the shell, and the program never hears it. After 20 seconds, it's killed. **With every release**, everything that's running at that moment is cut off, and the careful code for stopping has never run. `exec /app/orders` would be enough |
| 2 | `Shutdown` without a wait | If 1 is repaired: requests that arrive in the next second or so are refused |
| 3 | 30 seconds for `Shutdown`, 20 seconds until the kill | requests that take longer than 20 seconds |
| 4 | `maxSurge: 0`, `maxUnavailable: 2` | during a release, one of three instances carries everything. At 40% load, that's 120% |
| 5 | `:latest` | instances with the same configuration run different programs, and `rollout undo` brings back... `latest`. There's no way back |
| 6 | Migration at the start of each instance | several at once, while old instances are still running. If one takes longer than the liveness check allows, it's killed in the middle and begins again |
| 7 | The liveness check asks the database | the database is slow for 10 seconds, and **all** instances are killed at the same time. That's the outage once a quarter |
| 8 | The limit comes from a `ConfigMap` that's changed in place | a change arrives whenever an instance happens to restart. Weeks later, for one of them |
| 9 | 80% of `100m` | that's 0.08 of a core. With work for 1.6 cores, the autoscaler wants 20 instances. At night, it goes down to 1, and a restart of this one is an outage |
| 10 | 100 × 30 connections | 3,000. The database takes a few hundred. On the day with the most customers, new instances take the connections away from the working ones |

And one that's only half a mistake: the password is in the environment, so it arrives with the next start. After a change, you have to bring out all instances anew, before their connections end ([Chapter 8](./08-secrets-and-certificates.md#a-new-password-for-the-database)).

No. 1 depends on the shell. In a test with `dash` from Debian 13, the program heard nothing. The shell of BusyBox, which Alpine uses too, replaced itself with the last program, and everything worked, by accident.

Two lines look suspicious and are fine: `defer db.Close()` runs *after* `Shutdown`, and that's the right order. And `ListenAndServe` in a goroutine ends as soon as `Shutdown` begins, but `main` waits for `Shutdown` itself. (Its error should be logged, though. If the port is taken, this program waits forever and says nothing.)

You've found others, such as the missing memory request or the missing `PodDisruptionBudget`? They count if you can name the request that fails.

If you may only repair one thing today, take **7**. It turns a slow database into a complete outage. Then 1, because every release benefits from it.

</details>

## Part E: four calculations (15 minutes)

1. Your service has 1,200 requests per second and 0.2% errors. The canary gets 2% of them. You want to notice if the errors double. How long does the canary have to run? (Formula in [Chapter 2](./02-deployment-strategies.md#how-large-and-for-how-long))
2. 140 certificates are valid for 45 days, and a job renews each after two thirds. How many renewals is that per day? The alarm comes when a certificate has 10 days left. For how long has the job been broken by then, and how much time do you have?
3. Four regions in one time zone, each 60% busy at the peak. One fails. How busy are the others if its users are spread equally, and how busy is the neighbor if all of them go there?
4. An instance waits 5 seconds after the signal, its longest request takes 25 seconds, and then it writes its last metrics (3 seconds). Which `terminationGracePeriodSeconds`? There are 12 instances, `maxSurge: 3`, `maxUnavailable: 0`, and a new one needs 20 seconds until it's ready. How long does a release take at least, until the last old instance is gone?

<details>
<summary>Solution to Part E</summary>

1. With *p* = 0.002 and *q* = 0.004: (4 × 0.0447 + 1.3 × 0.0632)² / 0.002² = 0.0682 / 0.000004 ≈ **17,000 requests**. The canary gets 24 per second, so about **12 minutes**.
2. Every 30 days: 140 / 30 = **4.7 per day**. The certificate should have been renewed with 15 days left. At 10 days, the job has been broken for **5 days**, and you have **10**.
3. 60% × 4/3 = **80%**, and 60% × 2 = **120%**. The neighbor falls over, and then the next one gets three times its load.
4. 5 + 25 + 3 = 33, plus some reserve: **40 seconds**. The release has 12 / 3 = 4 rounds of 20 seconds until the new ones are ready, because Kubernetes doesn't wait for the old ones to *end* before it starts the next three. That's 80 seconds, and the last old ones need up to 33 more: **a little under two minutes**.

</details>

## Part F: "nothing changes in December" (20 minutes)

A message from the management:

> After last week's outage, I'd like to propose a freeze: from December 1 to January 6, nobody changes anything in production. Our figures show that two thirds of all outages come from changes, and in December, we make a third of our revenue. Please confirm.

You release 20 changes per working day. Answer in at most ten sentences. Your answer must contain: what's right about the proposal, what happens on January 7, what a freeze does *not* freeze, and a counterproposal that you'd sign.

<details>
<summary>Solution to Part F</summary>

> You're right that changes cause most of our outages, and that December is the wrong time for risks. But a freeze moves them, it doesn't remove them. In five weeks, about 500 changes pile up. If two in a hundred have a mistake, as in the past, that's ten mistakes, in one release, on January 7, and we'd have to find out which of the 500 are to blame.
>
> A freeze also doesn't stop everything. Certificates expire, security holes are published, customers do new things, and somebody will have to change something urgently, in the least practiced way.
>
> My proposal: from December 1 on, we pause the changes that we can't take back within five minutes. That's changes to database tables, infrastructure and formats. All others go on, one at a time, in smaller steps than usual, Monday to Thursday, 9 to 15 o'clock, with an automatic way back. On the four days with the highest revenue, nothing is released, and somebody is there.
>
> By Friday, I'll go through the outages of last December *and January*, and mark which of them a freeze would have prevented, which it would have caused, and the same for this rule. If the freeze is better, we'll do the freeze.

**What makes it a good answer:**

- **It takes the wish seriously.** The figure is plausible, and the fear is justified.
- **It gives a number that a manager can check:** 500 changes, ten mistakes, one day. With 0.98 to the power of 500, the chance that such a package is free of mistakes is 0.004%.
- **It cuts at the right place.** "Can we take it back?" is a better line than "is it a change?"
- **It offers a test with a date,** and says in advance what would change its mind.

**Weak answers:** "Freezes are outdated" is a slogan. "OK, but we need exceptions" gives you a freeze with 40 exceptions, and each one is negotiated under pressure. And "our pipeline is safe" was refuted last week.

If the answer is still "freeze", then agree on two things in writing: who may make an exception at night without asking, and that the first releases in January come in pieces of 20.

</details>

## Rubric

| Part | Solid | Strong |
|---|---|---|
| A | six of eight, with the right reason | all eight, and both halves of 3 and 6 |
| B | the old readers named, both of them, and the way back judged correctly | the 0.9% recognized as the warning, (C) with a condition for each cart, and a release order in which all readers come first |
| C | a plan without a gap, and the right job | an order of events for (a) and (b), the removed number, `support` in the right place, and the review of release A |
| D | seven of ten, with the request that fails | all ten, the two innocent lines recognized, and a reasoned order for the repairs |
| E | three of four | all four, and for 4, the overlap of the rounds |
| F | a counterproposal with a rule | a number that can be checked, a line that asks for the way back, and an offer to change your mind |

If Part B was hard, repeat [Chapter 3](./03-compatibility.md) and then [Chapter 7](./07-rollbacks.md). If you had (b) as the right answer in Part C, run `wronglab plan`, and then read [Chapter 4](./04-online-migrations.md#seven-ways) once more.

## After the checkpoint

- Take the last format that you've changed at work, and write down who reads it. *All* of them. Ask in the chat who you've forgotten.
- Look at your canary or your release rules. Is there a comparison of the old version with itself?
- Do the [deployment pass](./12-project-deployment-pass.md), if you haven't yet. No. 8 of its ten bad releases is Part B.
- Module 22 is about the large projects. There, everything from this stage comes together, and the first thing you'll need is a way to release them.
