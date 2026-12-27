---
title: "20 · System Design"
description: "A design method with numbers, building blocks and what they cost, and nineteen case studies that begin with the hard part and end with what breaks the design: small data that everybody needs, more data than one machine can hold, and systems that act on people and money. Then ten decisions with the number at which they flip, the design interview, and a checkpoint against the clock."
---

# 20 · System Design

<span class="status status--draft">draft</span> · Stage 6 · Size XL · Prerequisites: everything through [19](../19-security/index.md); for Part 1 especially [10](../10-scalability/index.md), [11](../11-distributed-foundations/index.md) and [13](../13-consensus-and-coordination/index.md), for Part 2 [07](../07-storage-engines/index.md), [09](../09-caching/index.md), [14](../14-messaging/index.md) and [15](../15-observability/index.md), for Part 3 [08](../08-databases/index.md), [13](../13-consensus-and-coordination/index.md) and [17](../17-reliability/index.md)

## Why this module exists

Four teams have four different problems, and all of them draw the same picture. A review buys four systems because of one number that nobody has checked. A rate limiter counts perfectly and refuses the best customers. A client loses 45% of its requests although every single server is healthy, because it believes its list.

You know the mechanisms by now. System design means choosing among them, and being able to say *why*. Experienced engineers rarely fail because they don't know a tool. They fail because the picture is there before the problem: "notifications, so a queue and workers", "chat, so WebSockets and Redis". Nobody has asked how much, how exact, and what happens if it's gone.

This module teaches a method and applies it to nineteen systems. The case studies aren't solutions to learn by heart. They're worked examples of reasoning, and they only help if you've tried it yourself before. So each one begins with 45 minutes and an empty page.

## You should be able to

- Run the method on an unfamiliar problem in 45 minutes: a few questions that decide something, numbers with the guess that matters most, the hard part in one sentence, the simplest thing that works, and what you've left out and why.
- Say for each box in a drawing which number or promise would take it away.
- Estimate with CPU time per operation whether one machine is enough, and calculate what a design costs per month at three sizes.
- Attack your own design: failure modes, scaling limit, security, operation, and how it changes at 10× and 100×.
- Decide how much agreement a problem really needs: none (IDs), roughly the same number (limits), a copy that's a little old (flags, discovery), or exactly one (locks).
- Design the unusual moments: the client with an old list, the service that comes back empty, the holder that doesn't know whether it still holds.
- Say for a store where its data has weight: how long a machine takes to repair, what the journey between zones costs, and whether the design still *works* while a zone is away.
- Decide whether work belongs to writing or to reading (an index, a sum, a column), from how often somebody asks.
- Separate what must be fast from what must be right, give both numbers different names, and count everything again when the rule changes.
- Find the point in a design after which nothing can be taken back (a message, a payout, an order that everybody has seen), and put the checks in front of it.
- Treat "unknown" as a third answer next to yes and no, and say who ends it and by when.
- Design the way of a *change* through a system, and not only the way of a request.
- Give each classic decision the number at which it flips, and write that number into the record and into the monitoring.
- Present a design in 45 minutes to somebody who interrupts you.

## Part 1: small data that everybody needs all the time

1. [Four teams had four problems, and they drew the same picture](./01-the-design-method.md) — twelve steps, which questions are worth a minute, the design sheet, and a worked example with parcels.
2. [One number that nobody had checked, and four boxes too many](./02-building-blocks.md) — what one of each can do, limits by contract, the bill at three sizes.
3. [42 of 100 random guesses led somewhere](./03-url-shortener.md) — URL shortener: how long a code must be, what a visitor waits for, a promise for decades.
4. [The serial numbers knew more than the spies](./04-unique-ids.md) — unique IDs: eight ways against six accidents.
5. [The limiter worked perfectly, and refused the best customers](./05-rate-limiter.md) — rate limiter as a service: the number, the dry run, the letter.
6. [An old flag was used again, and it cost 460 million dollars](./06-feature-flags.md) — feature flags for 60,000 servers: off fast, on slowly.
7. [Replacing 5,000 copies of a program moved 22 terabytes](./07-service-discovery.md) — service discovery: what to send, and what to believe.
8. [It was so reliable that it had to be switched off on purpose](./08-lock-service.md) — lock service: two failures, two numbers.

The six systems are in this order on purpose. They need more and more agreement. For an ID, nobody asks anybody. A limit is roughly the same number everywhere. Flags and addresses are copies that may be a little old. A lock belongs to exactly one. Watch how the price rises with every step.

## Part 2: more data than one machine can hold

9. [The login got slower because somebody else had a good idea](./09-distributed-cache.md) — distributed cache: whose memory is it, and a machine that comes back.
10. [Replacing one dead machine took thirty hours](./10-message-log.md) — message log: the weight of data, the journey between zones, and one question to every team.
11. [The metrics failed at the moment when everybody looked](./11-metrics-ingestion.md) — metrics ingestion: data turned by 90 degrees, and series that are born.
12. [The logs of the outage arrived after the outage](./12-log-aggregation.md) — log aggregation: when an index pays, and ten times as much on the worst day.
13. [For two years, a number was up to 80 percent too high](./13-event-processing.md) — event processing: a fast number, a right number, and a year counted again in an hour.
14. [The files were there. The list of the files wasn't](./14-object-storage.md) — object storage: pieces instead of copies, wrong bytes, and the 2 TB that everything depends on.
15. [Three successful searches, and then they asked a colleague](./15-search.md) — search: sixty questions, and most of the famous improvements did nothing.

In these seven, the same bytes are written once and read very differently often. A cached value is read all the time, a log line almost never. Ask that first, and most of the design follows: who does the work, the writer or the reader?

## Part 3: systems that act on people and money

16. [The alarm took one minute, and the correction took 38](./16-notifications.md) — notifications: until when a message is useful, how large a first step must be, and when not to send.
17. [A bank lost its list of nightly jobs, and it took three weeks to catch up](./17-job-scheduler.md) — job scheduler: deadlines instead of starting times, jobs that didn't begin, and the morning after a lost night.
18. [Both phones showed the same four messages, and one of them meant yes](./18-chat.md) — chat: one number that does three jobs, a push that's only a hint, and green dots that cost more than the messages.
19. [The hotel was full, and every night a room was empty](./19-booking.md) — booking: this room or a room, holds that end, and five websites with old copies.
20. [On Christmas Day, a bank made 75,000 payments twice](./20-payments.md) — payments: paid, declined and unknown, and a comparison that sees what nobody reports.
21. [One customer changed a setting, and 85 percent of a network answered with errors](./21-api-gateway.md) — API gateway: what each step costs, and yesterday's requests decided a second time.

In these six, a mistake leaves the building. A cache can be emptied and an index can be built again. A message has been read, a guest stands at the reception, and the money is in somebody else's account. So the question is always the same: *where's the point of no return, and what do we check in front of it?*

## At the end: decide, explain, prove it

22. [Two teams decided the opposite, and both were right](./22-decision-catalog.md) — ten decisions with their numbers, how far 26 systems were away from them, and eight sentences that came back.
23. [Two candidates drew the same picture, and one of them got the job](./23-interview-perspective.md) — the design interview: what the other side writes down, and a program that interrupts you.
24. [Checkpoint: a whole country at eight o'clock, and 27 million price labels](./24-checkpoint.md) — two timed designs at three sizes, an attack, a move without a second attempt, and five calculations.

## How to work with a case study

1. Read only the story and the box "Attempt first". Then close the page.
2. Fill in the [design sheet](./01-the-design-method.md#the-design-sheet) in your `notes/`, with a clock beside you. Write down your predictions.
3. Read the rest and mark where you decided differently. A difference isn't a mistake. A difference without a reason is one.
4. Run the lab and change one number. When does the answer flip?
5. A week later, attack your own sheet: five failures that aren't on it yet.

## Experiments

Only `blocklab` needs Docker (and `ranklab -pg` and `roomlab -pg`). Commands and running times are in `projects/labs/20-system-design/README.md`.

| Experiment | What it shows |
|---|---|
| `asklab` | 93,312 possible worlds, twelve questions, and what each one saves |
| `blocklab` | The same 1 KB through a map, HTTP, Redis, PostgreSQL and NATS (Docker) |
| `billlab` | One service, three sizes, and the bill for each |
| `shortlab` | Five ways to make a short code, how fast one is guessed, and redirects in your own browser |
| `idlab` | Eight ways to make an ID, six accidents, and what a stranger learns from five IDs |
| `replaylab` | An hour of traffic from 5,000 customers against eight limits |
| `flaglab` | A flag is switched off on 60,000 servers; who notices, and who never does |
| `disclab` | The bytes of a deployment, and four kinds of clients in nine accidents |
| `leaselab` | 200 years of a lock service with its outages |
| `sharelab` | Five teams share one cache, divided in six ways; a machine goes, and comes back |
| `weightlab` | 100,000 years of a message log, and the monthly bill of five designs |
| `serieslab` | Three layouts for time series on a real disk, and a day on which series are born |
| `needlelab` | The same million log lines in an index, in pieces and in columns, with five questions and an outage |
| `recountlab` | Three days of clicks counted at four moments, and everything again from the beginning |
| `piecelab` | A small Reed–Solomon code, zones that disappear, and a wrong byte that spreads |
| `ranklab` | A search engine over this book, judged by 60 questions |
| `belllab` | A campaign with a mistake in it, and a week of notifications for 20,000 people under seven rules |
| `nightlab` | A night with 10,000 jobs, with enough machines and with one too few |
| `chatlab` | Conversations on a bad network, sorted in four ways, and what a chat really sends |
| `roomlab` | 79,000 real bookings of a hotel sold again, holds, partners with old copies, and four transactions in PostgreSQL |
| `matchlab` | A day of payments with a provider that sometimes doesn't answer, and the comparison at night |
| `gatelab` | A gateway as a real process, one step after the other, and twelve wrong changes against four checks |
| `fliplab` | Ten decisions, the number at which each one flips, and how certain it is |
| `drill` | An interviewer with twelve problems, a clock and interruptions |
| `eightlab` | The morning of the exam results. **It's the solution to a part of the checkpoint** |

`blocklab` was measured with Go 1.26.6, PostgreSQL 18.7, Redis 8.12.2 and NATS 2.15.4 on Ubuntu 24.04, Linux 6.8.0-155, a Ryzen 7 5800U with 16 threads and 14 GB of memory, **on battery** and with a warm processor. The times in `serieslab`, `needlelab`, `recountlab`, `piecelab` and `ranklab` come from the same computer, also on battery. `gatelab`, `eightlab` and `roomlab -pg` were measured on it **with the charger**, so don't compare their times with the others. All the rest are simulations or calculations, and their results don't depend on the computer. The prices are list prices from December 2026.

## Projects

No new code. Each case study gives you a design in your `notes/`, written before you've read ours. At least ten of them become the portfolio for [Graduation](../00-orientation/06-graduation.md). Seven chapters continue your own projects at a larger size: [P2.1](../06-go-production/15-project-config-service.md) in Chapter 6, [P2.6](../11-distributed-foundations/11-project-service-discovery.md) in Chapter 7, [P3.3](../13-consensus-and-coordination/14-project-lock-service.md) in Chapter 8, [P2.5](../09-caching/11-project-distributed-cache.md) in Chapter 9, [P3.5](../14-messaging/15-project-event-processing.md) in Chapter 13, [P3.4](../13-consensus-and-coordination/15-project-scheduler.md) in Chapter 17, and the [limiter of Module 10](../10-scalability/09-rate-limiting-at-scale.md) in Chapter 5. Two chapters are designs for what you'll build in [Module 22](../22-advanced-projects/index.md): Chapter 11 for P4.1 (metrics) and Chapter 21 for P4.2 (gateway).

## Source expedition

- **Kubernetes, `staging/src/k8s.io/endpointslice/reconciler.go`**: how does the controller decide which slice an address goes into, so that few slices change?
- **etcd, `client/v3/concurrency/session.go`**: how many states does a session have here? What does your program learn if the service is away for 20 seconds, and when?
- **`google/uuid`, `version7.go`**: what happens if two IDs are made in the same moment, and where does the random part come from?

The question for all three: *what does this code do in the moment in which nobody knows the truth?*

And for Part 2:

- **Prometheus, `tsdb/head.go`**: what does the memory hold for each series, and when does a dead one leave?
- **`klauspost/reedsolomon`, `reedsolomon.go`**: find the matrix. What does the library do with a piece that's wrong instead of missing?
- **Lucene, `BM25Similarity.java`**: the formula has two numbers that you can change. Which one did nothing in `ranklab`, and why?

The question here: *who does the work, the one who writes or the one who reads?*

And for Part 3:

- **Kubernetes, `pkg/controller/cronjob/utils.go`**: a comment describes a controller that stood still from Friday until Tuesday, and what should happen to 80 missed runs. How many does the code really begin? Which of the four kinds in Chapter 17 is that?
- **Synapse (a Matrix server), `synapse/storage/util/id_generators.py`**: several processes give out numbers for the same stream. What may a reader see while no. 6 is still being written and no. 7 is finished?
- **Envoy, `tools/router_check/router.cc`**: a program that decides requests with a table of routes and sends nothing. What would you have to add so that it could compare yesterday's requests under two tables?

The question here: *what can't be taken back, and what does the code check before it?*

## Interview perspective

This module is the preparation for the design interview, but that's not all it is. Every chapter has a paragraph on how a strong answer sounds. The common thread in Part 1: say the hard part before you draw, calculate before you add a box, and ask "how would I know?" for every promise. In Part 2, it's the weight of data: how much is on one machine, how long to copy it, and who reads it how often? In Part 3, it's the point after which nothing can be taken back. The format, the timing and the traps have a [chapter of their own](./23-interview-perspective.md), with two conversations to grade.

## Checkpoint

[Three hours in six parts](./24-checkpoint.md): eight statements to judge, two complete designs of 45 minutes for problems that you haven't seen, a finished design with ten flaws, a move that has only one attempt, and five calculations. Solutions are collapsed, and there's a rubric.

The other half of the checkpoint is what you've collected on the way. Compare your first design sheet with the nineteenth.
