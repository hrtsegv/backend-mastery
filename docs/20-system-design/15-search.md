---
title: "Three successful searches, and then they asked a colleague"
sidebar_label: "Case study: search"
description: "A search engine over this book, with 60 questions whose right answers were written down first. One simple rule lifts the right chapter to the first place 18 more times, and three famous improvements together lift it once. Why permissions belong into the index, and why one company is one part."
---

# Three successful searches, and then they asked a colleague

*This story is constructed.*

In March, a company replaces its document search. The new one answers in 12 ms instead of 900, and there isn't a single error. For three months, the dashboard is green.

In June, one of the developers happens to stand behind a customer. The person types `vacation 2026`, looks at the first page, and shakes their head. They type `holidays`. Then `days off`. Then they open the chat and ask a colleague. The right document had been there the first time, at place 14.

The dashboard counted three successful searches.

:::note[Attempt first]
Take 45 minutes and an empty [design sheet](./01-the-design-method.md#the-design-sheet). 50,000 companies keep their documents with you, 200 million in total, 3 KB each on average. The largest company has 5% of them. People search 500 times per second at the peak, and expect an answer within 200 ms. A new document should be found after five seconds. Everybody belongs to one company and may see only a part of its documents. Say as well how you'll know that the search *finds the right thing*.

Predict as well: (a) `ranklab` searches this book with 60 questions. If it simply counts how often the words appear, a right chapter comes first 15 times. Then come the famous improvements: rare words count more, a better formula (BM25), words in the title count more, endings are cut off. Which one helps most, and how often is the right chapter first in the end? (b) A person may see the documents of 2 of 50 teams. The search finds the ten best documents, and removes the ones that the person may not see. How many of 60 searches show an empty page?
:::

## The hard part

*The most important failure makes no error. The answer comes quickly, and it isn't what the person was looking for.*

So this design doesn't begin with servers. It begins with a list of questions.

## Sixty questions

For the lab, I wrote down 60 things that somebody might type: `cache stampede`, `test only fails at night`, `customer was charged twice`. Next to each, the chapters that would be a right answer. Only then did I search for the first time. The corpus is this book, 263 chapters from Modules 1 to 19:

| | A right chapter is first | Among the first three | Moved up | Moved down |
|---|---:|---:|---:|---:|
| Count the words | 15 | 23 | | |
| **Rare words count more** | **33** | 45 | **42** | 3 |
| BM25 | 32 | 42 | 15 | 16 |
| + words in the title count 5 times | 32 | 42 | 3 | 4 |
| + endings cut off (*restarts* = *restarted*) | 34 | 45 | 10 | 12 |
| **+ the three best sections of a chapter** | **38** | 49 | **18** | 6 |
| + 16 synonyms | 39 | 51 | 6 | 3 |
| *PostgreSQL's own ranking* | *30* | *39* | | |

**One rule does most of the work.** In `what happens when redis is lost`, the word *is* appears everywhere and says nothing. *Redis* says nearly everything. If you count words, *is* wins. If a word counts more the rarer it is, the right chapter moves up in 42 of 60 searches.

**Then come three recipes that you'll find in every book, and they do nothing.** Together, they gain one question. BM25 makes long texts pay for their length, but these chapters are all about equally long. (It also stops counting a word after a few repetitions. That's the second experiment.) The title counts five times, but this book's titles are little stories. They aren't bad ideas. They're answers to a problem that this corpus doesn't have. **What helped others doesn't have to help you.**

**The next big step isn't a formula.** It's the question what a *result* is. A chapter has 17 KB and mentions nearly everything somewhere. If you search the sections, and give a chapter the points of its three best ones, 18 searches get better.

And look at the last column. Every step made something *worse*. Without a list, you'd hear only about these.

:::note[How much is chance?]
With 60 questions, 33 or 34 is the same. Don't compare the totals, count the movements: 42 up and 3 down isn't chance, 15 and 16 is. And I know the words of this book, because I wrote it. For a stranger, all numbers would be lower.
:::

## Half of the list stays closed

For the last step, I looked at the questions that failed, and wrote 16 synonyms for them: *postgres* is *PostgreSQL*, *bad* message is *poison* message. But I only looked at the odd ones:

| A right chapter is first | 30 questions I had looked at | The other 30 |
|---|---:|---:|
| without synonyms | 20 | 18 |
| with synonyms | **22** | **17** |

For the questions that they were made for, the synonyms help. For the others, they do harm: *server* now also finds *instance* and *node*, and those are everywhere. So `load balancer prefers the broken server` loses its first place.

With only one list, I'd have reported a success. **Improve with one half, and check with the other.** That's the whole difference between improving a search and polishing a demo.

## What it costs

| 4.5 MB of text in 3,669 sections | |
|---|---:|
| Index: which word is where, with positions | 1.6 MB, 36% of the text |
| Building it, one core | 19 MB per second |
| One search, one core | 0.6 ms |

In [Chapter 12](./12-log-aggregation.md), an index was a bet that nobody would win. Here, it's won 500 times per second.

For 600 GB of text, that's an index of 220 GB, and nine hours of work for one core. Remember the second number: **with 16 cores, you can build everything again in 33 minutes.** You'll need that every time you change a rule.

And here's a gift. 200 million documents belong to 50,000 companies, so the average company has 4,000. That's about as much as this book has sections, and a naive program needs 0.6 ms for it. Nobody ever searches 200 million documents. You have 50,000 small problems, and a few large ones.

So **divide by company, not by document**. Then each search asks one machine, instead of asking 50 and waiting for [the slowest one](../16-performance/03-tail-latency.md). And "rare" means rare *in this company*. Otherwise the documents of strangers would decide about the order of your results.

Only the largest companies are different. With 10 million documents, the naive program would need 1.7 seconds. They get several parts that are searched at the same time, in an engine that skips documents as soon as they can't reach the first page any more.

## Permissions belong into the search

A person may see the documents of 2 of 50 teams. The simple way is to search first, and then remove what isn't allowed:

| | |
|---|---:|
| Results that are left, of 10 | 0.3 |
| **Searches that show an empty page** | **43 of 60** |
| Results to look at until a page is full | up to 610 |
| "2,309 results found", but this person may know about | 81 |

The empty page is a bug that you'd notice. The last line is one that you wouldn't. Whoever types `layoffs` and reads "14 results found, 0 shown" has learned enough.

So every document in the index says who may find it, and the search only looks at those. The count, the suggestions while typing, and the statistics about rare words come from permitted documents too. Then the ten results are [checked once more](../19-security/05-authorization.md) in the database, since a permission may have been taken away a second ago.

## The architecture

```mermaid
flowchart LR
  P["Person"] --> S["Search<br/>adds company<br/>and groups"]
  S --> X[("Index nodes<br/>one company<br/>= one part")]
  D[("Documents<br/>PostgreSQL")] -- "outbox" --> I["Indexer"] --> X
  S -. "may they see<br/>these ten?" .-> D
```

```yaml
company:  8812            # decides on which node this is
document: 5519023
version:  17              # an older version never replaces a newer one
groups:   [sales, board]  # who may find it
title:    "..."
text:     "..."
```

The index isn't the truth. It's a copy that you can throw away. Every change gets there through an [outbox](../14-messaging/10-outbox-and-cdc.md). Finished parts are never changed: new documents go into small new ones, every second, and these are merged later, [like in an LSM tree](../07-storage-engines/06-lsm-trees.md).

All of this fits on six machines with 64 GB each, for about $1,900 per month. **[Approximation]** (Two copies of the index, AWS list prices, December 2026.)

| Rejected | Because | What would change our mind |
|---|---|---|
| PostgreSQL's text search | it [doesn't know which words are rare](https://www.postgresql.org/docs/18/textsearch-controls.html), and it has to read every row that matches | under a few million documents. Then it's the right first version: a few lines of SQL, and 30 of 60 |
| One index, divided by document | every search asks all nodes, and strangers decide what's rare | one catalog for everybody, like in a shop |
| Searching by meaning only | see below | questions in whole sentences |
| A provider | our customers' documents would be at another company | nobody here wants to do this for years |

**Promises.** 95 of 100 searches take less than 200 ms. A new document is found after five seconds. What you may not read, you can't find, and you can't count. And no release makes our list of questions worse.

**Five failures.**

1. *A node dies.* The second copy answers. A company's part is small, so it's somewhere else within seconds.
2. *The indexer is behind.* People don't find what they've just written, and write it again. So the page says: "changes from the last ten minutes may be missing".
3. *One search is huge,* like `a*`, or 3,000 words. After 200 ms, it stops and shows what it has.
4. *A new index is worse than the old one.* The old one is still there. Switching back takes a second.
5. *Index and database disagree.* A nightly comparison counts and compares versions. The check of the ten results hides what no longer exists.

**Attackers.** Besides the counts: suggestions while typing that contain words from other people's documents. Documents stuffed with words, so that they come first. And the list of all searches is a secret of its own. People type names, illnesses and passwords.

**What we watch.** Three numbers that would have shown the story in March: searches without any click, searches that are repeated within 30 seconds *with other words*, and empty pages. Every night, the list of questions runs against the real index.

## And the meaning?

`days off` doesn't find a document about `vacation`. A language model can turn each section into about 1,000 numbers, so that similar meanings are close together. That finds the vacation.

It has other weaknesses. It's bad at `invoice 4711`. It always finds *something*, even if nothing fits. And 4 KB per section are 2.4 TB for our documents, eleven times as much as the index of words. **[Approximation]** A comparison from 2021 with [18 collections](https://arxiv.org/abs/2104.08663) found that BM25 is hard to beat with documents that a model hasn't seen in training. The best results came from a second step that reads the first candidates once more, and that step was expensive. Models have changed since then, so don't trust this sentence. Measure.

So use both, and merge the two lists. Whether it's worth it, your questions will tell you. (Slack improved its search with something else entirely: [who has written it](https://slack.engineering/search-at-slack/), and how close that person is to the one who searches. Clicks on the first place rose by 27%.)

## Ten times, a hundred times

At **10×**, there are more nodes and nothing else changes. Companies are independent.

At **100×**, or for a public shop, everything is in *one* index, and then the classic problems arrive: many nodes per search, the slowest decides, and two rounds, a cheap one for 1,000 candidates and an expensive one for the order.

At **a hundredth**, 2 million documents, use PostgreSQL. And keep the list of questions. It's worth even more there, because it tells you when to stop.

## What breaks this design?

- **Languages.** Cutting off endings works differently in each. In German, words grow together. In Japanese, there are no spaces.
- **Clicks aren't answers.** People click on what's at the top. At Slack, each place got 30% more clicks than the one below it. Whoever learns from clicks learns their own order.
- **The list gets old.** People search for other things next year. Every quarter, 50 questions are replaced by real ones.
- **A person changes teams,** and 300,000 documents get new groups. So don't write persons into the index, write groups, and look up the person's groups with each search.

## Experiment

```bash
cd projects/labs
go run ./20-system-design/ranklab         # 3 s
go run ./20-system-design/ranklab -pg     # 7 s, needs Docker
go run ./20-system-design/ranklab -show   # the first three results
```

1. Write ten questions of your own at the end of `questions.txt`, with the right chapters, *before* you search. How often is yours the first one? Compare with my 60. The difference is what I know about my own words.
2. Let each word count only once, no matter how often it appears (`k1` = 0). Predict the result for whole chapters, and for sections. Why is the difference so large?
3. The person may see half of the teams (`mine` = 25). Is "search first, then remove" good enough now? Where would you draw the line?

## Exercises

1. **Calculation.** 40 million documents of 2 KB, the index has 36% of the size of the text, and there are two copies. How large is it? How long do eight cores need to build one, at 19 MB per second each?
2. **Decision.** The database, an index of words, meaning, or no search at all: (a) 3,000 help pages and customers who write whole sentences, (b) an order by its number, (c) 20 million products of a shop, (d) "the newest documents of my team"?
3. **Debugging.** Since Monday, searches without a click have risen from 20% to 35%, but only for one company. The answers are as fast as before. Name three explanations. What do you look at first?
4. **Design.** Plan the list of questions for a real product: where do 200 questions come from, who decides what's right, and what happens if a change makes 12 better and 9 worse?

## Common misconceptions

- **"It's fast and has no errors, so it works."** That's how the story began.
- **"You need a search engine to begin."** PostgreSQL reached 30 of 60. All the work after that brought nine more.
- **"More rules, better results."** Three famous ones gained one question together.
- **"We'll check the permissions at the end."** Then 43 of 60 pages are empty, and the count tells the rest.

## Interview perspective

Asked for "a search for documents", most people draw nodes, parts and copies. Ask first: "How will we know that it finds the right thing?" Then: "Who may see what?" These two questions decide more than the choice of the engine. After that, divide by company, and calculate how small the average company is. Mentioning meaning and models is expected today. Saying how you'd find out whether they help is what stands out.

## Solution to the prediction

(a) **Rare words**: from 15 to 33. The other three together: 34. With sections and synonyms, it's 39 of 60 in the end. (b) **43 of 60.** On average, 0.3 of the ten results are left.

## Summary

- A bad search makes no errors. Watch what people do after it: click, type again, or give up.
- Write down questions and right answers before you change anything. Improve with one half, check with the other.
- One simple rule did most of the work. Which of the other ones help depends on your documents.
- Divide by company. Most companies are small.
- Permissions belong into the index, for the results, the count, and the suggestions.
- The index is a copy. Be able to build it again in half an hour.

## Further reading

- Isabella Tromba, John Gallagher and Jason Liszka, [*Search at Slack*](https://slack.engineering/search-at-slack/) (type: article). A search that's measured by what people do, and why clicks lie.
- Stephen Robertson and Hugo Zaragoza, [*The Probabilistic Relevance Framework: BM25 and Beyond*](https://www.staff.city.ac.uk/~sbrp622/papers/foundations_bm25_review.pdf), 2009 (type: paper). Where the formula comes from, by the people who made it. Section 3 is enough.
- PostgreSQL, [*Controlling Text Search*](https://www.postgresql.org/docs/18/textsearch-controls.html) (type: documentation). For your first version. The remarks about ranking are short and honest.
