---
title: "He asked whether he could remove two lines"
sidebar_label: "Code review"
description: "Code review as a skill: what to look at first, how to find what the diff doesn't show, how to write a comment that helps, and three realistic pull requests with ten planted bugs, each of them proven by a test."
---

# He asked whether he could remove two lines

This story is true, and you can read the original mails.

On May 1, 2006, somebody who looks after Debian's OpenSSL package has a problem. Valgrind, a tool that looks for memory errors, reports thousands of warnings in every program that uses the library. The cause is the random number generator, which mixes uninitialized memory into its pool. So [he writes to the developers](https://marc.info/?l=openssl-dev&m=114651085826293&w=2):

> What I currently see as best option is to actually comment out those 2 lines of code. But I have no idea what effect this really has on the RNG. […] What do you people think about removing those 2 lines of code?

He did everything that we ask of people. He explained the problem, showed the place, said what he *didn't* know, and asked the experts. An answer came on [the same day](https://marc.info/?l=openssl-dev&m=114652287210110&w=2):

> Not much. If it helps with debugging, I'm in favor of removing them.

The two lines look the same: `MD_Update(&m,buf,j);`. In one of the two places, `buf` really was uninitialized memory. In the other one, it was *all the randomness that programs pass in*. After the change, the only thing left that differed from one run to the next was [the number of the process, at most 32,768](https://www.schneier.com/blog/archives/2008/05/random_number_b.html). For nearly two years, Debian and Ubuntu made keys that anybody could guess. Months after the discovery, researchers [still found servers](https://hovav.net/ucsd/dist/debiankey.pdf) that used them.

There was a review, by a person who knew the code. It failed because the *question* was too small: two lines, without the file around them, about "debugging". Nobody saw a diff that said "the generator doesn't take any randomness now".

:::tip[Predict first]
Microsoft researchers sorted 570 comments from real code reviews. (a) How many of them were about bugs: 14%, 40%, or 65%? (b) At Google, how many lines does a typical change have? (c) Below, there are three pull requests. Each has tests, and all tests are green. How many of the ten planted bugs would `go vet` and the tests have found?
:::

## What a review can do

Ask a team why it reviews code, and the first answer is "to find bugs". Then look at what's written in the reviews. In [the study](https://sback.it/publications/icse2013.pdf), it was the first reason for managers and developers, and in the comments, bugs were only in fourth place: 78 of 570, **14%**. Most of these were small mistakes in the logic. What did reviews mostly contain? Improvements of the code (29%), and questions by people who wanted to *understand* it.

That's not a failure. Shared knowledge is a real benefit: after the review, two people know the code. But it explains why a green tick means so little. Bugs in the behaviour under load and failure are only found by somebody who *looks for them on purpose*.

There's one thing that helps more than any checklist. At Google, more than a third of all changes touch a single file, and the median change has [**24 lines**](https://sback.it/publications/icse2018seip.pdf). One reviewer is usually enough, and the whole process takes less than four hours at the median. If your pull request has 900 lines, it won't be reviewed. It'll be *approved*.

## The order

Most people read a diff from top to bottom, in the alphabetical order of the files. That's how you find typos. This is the order that finds expensive things:

1. **Should this exist?** Read the description only. Which problem does it solve? Is there a simpler way? If the answer is no, say it *now*, before you've written 20 comments about names. [Google's guide](https://google.github.io/eng-practices/review/reviewer/navigate.html) puts this first, too.
2. **What can't be taken back?** Formats, tables, public fields, events, money. Look at these files before everything else, because it's the only part where "we'll repair it later" isn't true.
3. **The one place where it happens.** Every change has a heart of 20 lines. Find it, and ask the four questions below.
4. **What isn't in the diff?** Who calls this? Who reads what's written here? This is where the worst bugs are.
5. **The tests.** Not "are there any?", but "which line could I delete without a test turning red?"
6. **Everything else.** Names, comments, structure. What a tool can check, a tool should check.

### Four questions for the heart

| Question | What you do with it |
|---|---|
| **It stops here. What then?** | Put your finger on each line that calls something else. The process dies there, or the answer gets lost, or it takes a minute. What's half done? |
| **Two at once?** | Two requests, two instances, the queue that delivers twice. Which line reads something, and which later line relies on it? |
| **Old and new at once?** | During the rollout, both versions run. What does the old one do with new data? |
| **What if somebody means harm?** | Which value comes from outside, and where is it believed? |

You know each of them from its own module. In a review, you ask all four, in five minutes, about 20 lines.

## Three pull requests

Now it's your turn. The programs are in `projects/labs/23-expert-practice/reviewlab`, and they compile. **Take 15 minutes for each, and write your comments down before you open the solution.** The exam of [Graduation](../00-orientation/06-graduation.md#7-code-and-design-review) works in the same way: finding everything isn't enough, a false alarm costs points, too. In each pull request, there's at least one place that looks wrong and is right.

### PR 1: prices without waiting

> **prices: answer at once, refresh in the background**
>
> When an entry is older than a minute, we now return the old price at once and load the new one in the background. p99 of the product page falls from 180 ms to 4 ms. `Get` returns a pointer now, so we don't copy the price on each call. There's also a counter for hits.
>
> Test: `TestAnswersAtOnceAndRefreshes`. Green, also under `-race`.

```go
// FLAWED: do not copy
func (c *Cache) Get(ctx context.Context, sku string) (*Price, error) {
	c.mu.RLock()
	e, ok := c.entries[sku]
	if ok {
		c.hits++
		price, old := e.price, c.now().Sub(e.fetched) > c.ttl
		c.mu.RUnlock()
		if old {
			c.refresh(ctx, sku)
		}
		return price, nil
	}
	c.mu.RUnlock()

	p, err := c.load(ctx, sku)
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.entries[sku] = &entry{price: &p, fetched: c.now()}
	return &p, nil
}

// refresh loads the price again, at most once at a time per SKU.
func (c *Cache) refresh(ctx context.Context, sku string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e := c.entries[sku]
	if e.refreshing {
		return
	}
	e.refreshing = true
	c.group.Go(func() {
		// The request may be over before we are.
		ctx, cancel := context.WithTimeout(
			context.WithoutCancel(ctx), 2*time.Second)
		defer cancel()
		p, err := c.load(ctx, sku)
		if err != nil {
			slog.Warn("refresh failed", "sku", sku, "error", err)
		}
		c.mu.Lock()
		defer c.mu.Unlock()
		c.entries[sku] = &entry{price: &p, fetched: c.now()}
	})
}
```

You're allowed to look into the rest of the package, as in real life.

<details>
<summary>Solution to PR 1</summary>

**Three bugs, two of them blocking.**

1. **A failed refresh stores a price of 0.** After the error, there's a log line and no `return`. So `p` is empty, and it's stored as fresh. The pricing service fails once, and for a minute, everything is free. *Proof: `TestProofAFailedRefreshMakesItFree`.* Before this change, an error reached the customer, which was worse for p99 and better for the company. The repair: keep the old price, set `refreshing` back, and try again after a pause.

2. **Everybody shares one price now, and somebody changes it.** This one *isn't in the diff*. `checkout.go` has contained this line for a year:

   ```go
   p.Cents -= p.Cents * discountPercent / 100
   ```

   As long as `Get` returned a `Price`, that was a copy. Now it's the entry in the cache. Five customers with a discount of 10% pay 900, 810, 729, 657 and 592. *Proof: `TestProofDiscountsAddUp`.* The compiler says nothing, because `p.Cents` is written in the same way for a value and for a pointer. The repair: return a value. It's 24 bytes. **Whenever a return type changes, look at every caller.**

3. **`c.hits++` under a read lock.** Several goroutines can hold an `RLock` at the same time, so that's a data race, and the counter counts too little: of 800,000 hits with eight goroutines, about 250,000 were counted in one run. The author's test has only one goroutine, so `-race` had nothing to see. The repair: `atomic.Int64`. *Proof: `RACE=1 go test -race -run Counter …`, which has to fail.*

**What looks wrong and isn't:** `context.WithoutCancel` is right here. Without it, the end of the request would cancel the refresh. The new entry without `refreshing: true` is right, too: that's how the mark is taken away. And `e` can't be `nil` in `refresh`, because entries are never deleted. (Mention that one if you like: "that's only true until somebody adds a limit for the size".)

</details>

### PR 2: refunds that don't fail any more

> **refunds: repeat when the provider answers 503**
>
> At the end of the month, the provider often answers with 503, and then the cancellation lands in the dead-letter queue. Now we try three times, with a growing pause. The idempotency key protects from paying twice. If all fails, the queue calls us again, as before.
>
> Test: `TestRepeatsAfter503`.

```go
// FLAWED: do not copy
// Cancel gives the money back and cancels the order. The queue calls
// it again if it returns an error.
func (s *Service) Cancel(ctx context.Context, id string) error {
	err := s.Store.Update(ctx, id, func(o *Order) error { // in a transaction
		if o.State == "cancelled" {
			return ErrAlreadyCancelled
		}
		refund, err := s.refund(ctx, o)
		if err != nil {
			return fmt.Errorf("refund %s: %w", id, err)
		}
		o.State, o.Refund = "cancelled", refund
		return nil
	})
	if errors.Is(err, ErrAlreadyCancelled) {
		return nil // a repetition from the queue
	}
	return err
}

func (s *Service) refund(ctx context.Context, o *Order) (string, error) {
	var err error
	for i := range 3 {
		if i > 0 {
			select {
			case <-time.After(s.Pause << i):
			case <-ctx.Done():
				return "", ctx.Err()
			}
		}
		key := rand.Text() // protects from paying twice
		var number string
		number, err = s.Provider.Refund(ctx, key, o.ID, o.Cents)
		if err == nil {
			return number, nil
		}
	}
	return "", err
}
```

<details>
<summary>Solution to PR 2</summary>

**Four bugs. The first two pay money twice.**

1. **The key is new for each attempt.** An idempotency key says "this is the same refund as before". A new one says "this is another refund". If the provider has paid and only its *answer* got lost, the second attempt pays again: 100 euros for an order of 50. *Proof: `TestProofALostAnswerPaysTwice`.* The author has the right word and the wrong line. A 503 usually means that nothing happened, and that's the only case in the test.

2. **The money moves before the commit.** If the commit fails, the refund has happened, and the order doesn't know it. The queue calls again, with a new key. *Proof: `TestProofAFailedCommitPaysTwice`.* Finding 1 moved out of the loop isn't enough here: the key has to survive the *process*. So derive it from the order (`"cancel-" + o.ID`), or store it first.

3. **A shipped order can be cancelled.** Only `"cancelled"` is refused, everything else is accepted. *Proof: `TestProofAShippedOrderIsRefunded`.* Was that in the old code already? Then it's no reason to block this pull request, but it's worth a ticket. The condition should name what's *allowed*: `o.State == "paid"`.

4. **Up to three calls to another company while a row is locked.** Before, it was one. With pauses and timeouts, a transaction now stays open for many seconds, at the end of the month, when many cancellations arrive. The connections run out, and then the *whole* shop stands still ([Module 8](../08-databases/07-locking.md)). *Proof: `TestProofTheRowIsLockedMeanwhile`.*

A good shape has three steps: set the state to `cancelling` and commit. Refund with a key made from the order. Set it to `cancelled` and commit. Each step can be repeated ([Module 20](../20-system-design/20-payments.md)).

**What looks wrong and isn't:** `time.After` in the loop is fine. `err` isn't shadowed: it's declared outside, and `number, err =` has no colon. And returning `nil` for an order that's already cancelled is right for a queue.

</details>

### PR 3: pages for the order list

> **orders: pagination**
>
> `GET /orders` returned everything, up to 40,000 orders for one customer. Now there are pages, with an opaque cursor. While I was at it, I renamed `total` to `total_cents`, because two people had already misunderstood it.
>
> Test: `TestAllPagesTogether`, with 95 orders and pages of 20.

```go
// FLAWED: do not copy
type Order struct {
	ID         string    `json:"id"`
	Customer   string    `json:"-"`
	Created    time.Time `json:"created"`
	TotalCents int64     `json:"total_cents"` // was: json:"total"
}

// cursor says where the next page begins.
// Clients treat it as a black box.
type cursor struct {
	Customer string    `json:"c"`
	Before   time.Time `json:"b"`
}

// in List, after the check of the limit (1 to 100):
at := cursor{Customer: who(r), Before: time.Now().Add(time.Minute)}
if s := r.FormValue("cursor"); s != "" {
	raw, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil || json.Unmarshal(raw, &at) != nil {
		http.Error(w, "bad cursor", http.StatusBadRequest)
		return
	}
}
// WHERE customer = $1 AND created < $2 ORDER BY created DESC
found, err := store.Orders(Query{at.Customer, at.Before, limit})
if err != nil {
	http.Error(w, "try again later", http.StatusInternalServerError)
	return
}
out := page{Orders: found}
if len(found) == limit {
	at.Before = found[limit-1].Created
	raw, _ := json.Marshal(at)
	out.Next = base64.RawURLEncoding.EncodeToString(raw)
}
```

<details>
<summary>Solution to PR 3</summary>

**Three bugs, and the first one is a hole in the security.**

1. **The cursor decides whose orders you see.** `at` begins with the customer who's logged in, and then the cursor overwrites it. Base64 isn't encryption. Whoever writes `{"c":"ann", …}` into it reads Ann's orders. *Proof: `TestProofACursorOpensForeignOrders`.* "Clients treat it as a black box" is a wish, not a check. The repair: no customer in the cursor. It always comes from the login ([Module 19](../19-security/index.md)).

2. **Orders with the same time disappear.** The next page begins with `created < last`. If five orders have the same moment and the page ends after the second, the other three are never shown. After an import, that can be thousands: of 95 orders with one time, the pages show 20. *Proof: `TestProofSameTimeIsSkipped`.* The repair: a second column that's unique, `(created, id) < ($2, $3)`, in the `ORDER BY` as well. The author's test has one order per second, so it couldn't see it.

3. **The new name breaks every old app, silently.** An app from last year reads `total`, doesn't find it, and shows 0. No error, no status, no line in a log. *Proof: `TestProofTheOldAppShowsZero`.* The new name is *better*, that's what makes it dangerous. The repair: send both until nobody reads the old one ([Module 21](../21-production-engineering/03-compatibility.md)). And please in a pull request of its own.

There's a fourth thing to *ask*, not a planted one: what does an old app do that expects all orders and now gets 20? It doesn't know `next`. Nobody can answer that from the code.

**What looks wrong and isn't:** the ignored error of `json.Marshal` can't occur with these two fields and times of today. A last page that's empty (100 orders, pages of 20) costs one request and no correctness. `FormValue` for a `GET` is fine.

</details>

**The answer to (c): none.** `go vet` is silent in all three, and all the authors' tests are green, two of them even with a good idea behind them. Of the ten bugs, a linter would perhaps have found one, the counter.

And look at *where* they were. One wasn't in the diff. Two were only visible if you put your finger on a line and asked "it stops here, what then?" Two hid behind words that sounded like safety: "protects from paying twice", "black box". **Where a comment claims something, check exactly that.**

## Writing it so that it helps

A comment has a purpose: the author should *do* something, and be able to. Four parts are enough: how important, what happens, for whom, a way out.

| Not like this | Like this |
|---|---|
| "This is wrong." | "**Blocking.** If the answer gets lost here, the second attempt has a new key, and the customer gets the money twice. Could the key come from the order's ID?" |
| "Why didn't you use a mutex?" | "**Question.** Can two requests reach this line at the same time? If so, `hits` counts too little." |
| "I'd call it `fetchPrice`." | "**Small, as you like.** `fetchPrice`? We've got a `load` in the parent package." |
| "This is a mess." | "I needed three attempts to understand this function. What if the part from line 40 on had a name of its own?" |

**Say how important it is, always, in the first word.** Without that, twelve comments look like twelve problems, and the author can't see that one of them costs money and eleven are taste.

Some more rules that prevent most quarrels:

- About the code, not about the person. "This function forgets", not "you forgot".
- If you're not sure, ask, and *check it first* if that takes less than five minutes. A test that proves your finding is the best comment there is.
- Say what's good, if it's meant seriously. People learn from that, too.
- After the second round about the same point, talk to each other. Then write down the result.
- [Approve it when it makes the system better](https://google.github.io/eng-practices/review/reviewer/standard.html), even if it isn't perfect.

**And as the author:** you're the first reviewer. Read your own diff in the browser before you ask somebody. Write into the description what you're *not* sure about, and where to look. The maintainer in 2006 did that. What would have helped him was a sentence that somebody can disagree with: "After this change, `RAND_add` ignores its input."

## What breaks this approach?

- **The review as the only net.** It finds what people can see. Races, lost answers and old clients are the job of [tests](../18-testing/01-what-does-a-test-buy.md), and the review asks whether they exist.
- **One person who reviews everything.** They become the bottleneck, and nobody else learns.
- **Days of waiting.** Then people put more into each pull request, so that waiting is worth it, and the reviews get worse. Answer the same day, even if it's only "tomorrow at ten".
- **Tired eyes.** After an hour, you read, but you don't see. Two reviews of 200 lines beat one of 400.

## Experiment

```bash
cd projects/labs
go test -v ./23-expert-practice/reviewlab/...
RACE=1 go test -race -run Counter \
  ./23-expert-practice/reviewlab/prices     # has to fail
```

1. The tests called `TestProof…` pass *because* the code is wrong. Repair one pull request after the other. Each repaired bug turns its proof red. Then turn the proof into a proper test.
2. After you've repaired PR 2, let the process die between two of your three steps, in the test. Who continues?
3. Take your own last three pull requests and go through them in the order above. What would you write today?

## Exercises

1. **Code review.** A pull request changes a timeout from 5 to 30 seconds, "because of errors at night". One line. What do you ask?
2. **Reasoning.** Your team wants two reviewers for every change. Changes now wait for a day on average, before it was three hours. What will happen to the *size* of the changes, and to the number of bugs that are found?
3. **Writing.** Write the comment for finding 2 of PR 1. The author is new, and proud of the 4 ms.
4. **Debugging.** You find a bug in the diff. Then you see that it was there before, two years ago. What do you do?

<details>
<summary>Solutions</summary>

1. Who's waiting behind it, and how long are *they* willing to wait?
   If the caller gives up after 10 seconds, 30 only means that we
   work for nobody. How many requests are in progress at the same
   time then (Little's law: six times as many)? What's slow at night,
   and has anybody looked? One line can be the most dangerous change
   of the week.
2. They'll get larger, because waiting is expensive. Larger changes
   are read less carefully. And each of the two relies a little on
   the other one. So probably *fewer* bugs. A second reviewer is
   worth it for the lower half of the table in
   [Chapter 1](./01-engineering-judgment.md): formats, money, access.
3. For example: "**Blocking, and easy to repair.** Going from 180 to
   4 ms is great. Since `Get` returns a pointer now, everybody shares
   the entry in the cache, and `Total` in `checkout.go` line 14
   subtracts the discount directly in it. So the second customer gets
   the discount twice. I've written a test that shows it (attached).
   If `Get` returns a `Price` again, it's gone, and copying 24 bytes
   won't be visible in the 4 ms."
4. Say it, and don't block this change with it, unless the change
   makes it worse (as in PR 2: the row was locked before, but for one
   call and not for three). Open a ticket with the proof. If it's
   about money or access, it's urgent, but still in a change of its
   own.

</details>

## Common misconceptions

- **"All comments answered, so it's reviewed."** Comments show what somebody saw. Ask what they *looked for*.
- **"Green tests, so I only have to look at the style."** It's the other way round. Style is what tools can do.
- **"Seniors find more bugs because they know more tricks."** They look in more places: at the callers, at the old version, at what happens when it stops.

## Interview perspective

More and more companies hand you a pull request instead of a puzzle. They watch the order. Weak: comments from line 1 on, eight about names. Strong: "First I'd like to know who calls this. Then the format, because that can't be taken back. The names can wait." Say aloud how sure you are, and name your *one* blocking comment at the end. Typical trap: a place that looks wrong and is right. If you're unsure, say "I'd check that", and how. Follow-up: "The author disagrees. What now?"

## Solution to the prediction

(a) 14%, fourth place. (b) 24 lines at the median. (c) None.

## Summary

- First whether it should exist, then what can't be taken back, then the heart, then what's not in the diff.
- Four questions: it stops here, two at once, old and new at once, somebody means harm.
- Where a comment promises safety, check exactly this promise.
- The first word of your comment says how important it is. The best one contains a test.
- Small changes are reviewed, large ones are approved.

## Further reading

- [Expectations, Outcomes, and Challenges of Modern Code Review](https://sback.it/publications/icse2013.pdf) — Bacchelli and Bird, 2013 (type: paper). What people expect from reviews, and what's in them.
- [Modern Code Review: A Case Study at Google](https://sback.it/publications/icse2018seip.pdf) — Sadowski and others, 2018 (type: paper). How it works with small changes and one reviewer.
- [How to do a code review](https://google.github.io/eng-practices/review/reviewer/) — Google (type: guide). Short, with a page about disagreements.
- [When Private Keys Are Public](https://hovav.net/ucsd/dist/debiankey.pdf) — Yilek and others, 2009 (type: paper). What happened after the two lines.
