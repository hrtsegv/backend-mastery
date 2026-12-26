---
title: "20 · System Design"
description: A design method with numbers, building blocks and what they cost, and case studies that begin with the hard part and end with what breaks the design. Part 1 of three is written, the method, the building blocks, and six systems that every other system needs.
---

# 20 · System Design

<span class="status status--drafting">drafting</span> · Part 1 of 3 is written (8 of 24 chapters) · Stage 6 · Size XL · Prerequisites: everything through [19](../19-security/index.md); for Part 1 especially [10](../10-scalability/index.md), [11](../11-distributed-foundations/index.md) and [13](../13-consensus-and-coordination/index.md)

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
- *(Parts 2 and 3)* Give the constraints that flip each classic decision, and present a design to a skeptical reviewer.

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

## Parts 2 and 3 (planned)

**Part 2: more data than one machine can hold.** 9. Distributed cache · 10. Message log · 11. Metrics ingestion · 12. Log aggregation · 13. Event processing · 14. Object storage · 15. Search.

**Part 3: systems that act on people and money.** 16. Notifications · 17. Job scheduler · 18. Chat · 19. Booking · 20. Payments · 21. API gateway · 22. The decision catalog · 23. Interview perspective · 24. Checkpoint, with timed designs at three scales.

## How to work with a case study

1. Read only the story and the box "Attempt first". Then close the page.
2. Fill in the [design sheet](./01-the-design-method.md#the-design-sheet) in your `notes/`, with a clock beside you. Write down your predictions.
3. Read the rest and mark where you decided differently. A difference isn't a mistake. A difference without a reason is one.
4. Run the lab and change one number. When does the answer flip?
5. A week later, attack your own sheet: five failures that aren't on it yet.

## Experiments

Only `blocklab` needs Docker. Commands and running times are in `projects/labs/20-system-design/README.md`.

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

`blocklab` was measured with Go 1.26.6, PostgreSQL 18.7, Redis 8.12.2 and NATS 2.15.4 on Ubuntu 24.04, Linux 6.8.0-155, a Ryzen 7 5800U with 16 threads and 14 GB of memory, **on battery** and with a warm processor. All others are simulations or calculations, and their results don't depend on the computer. The prices are list prices from December 2026.

## Projects

No new code. Each case study gives you a design in your `notes/`, written before you've read ours. At least ten of them become the portfolio for [Graduation](../00-orientation/06-graduation.md). Four chapters continue your own projects at a larger size: [P2.1](../06-go-production/15-project-config-service.md) in Chapter 6, [P2.6](../11-distributed-foundations/11-project-service-discovery.md) in Chapter 7, [P3.3](../13-consensus-and-coordination/14-project-lock-service.md) in Chapter 8, and the [limiter of Module 10](../10-scalability/09-rate-limiting-at-scale.md) in Chapter 5. The designs for P4.1 (metrics) and P4.2 (gateway) follow in Parts 2 and 3.

## Source expedition

- **Kubernetes, `staging/src/k8s.io/endpointslice/reconciler.go`**: how does the controller decide which slice an address goes into, so that few slices change?
- **etcd, `client/v3/concurrency/session.go`**: how many states does a session have here? What does your program learn if the service is away for 20 seconds, and when?
- **`google/uuid`, `version7.go`**: what happens if two IDs are made in the same moment, and where does the random part come from?

The question for all three: *what does this code do in the moment in which nobody knows the truth?*

## Interview perspective

This module is the preparation for the design interview, but that's not all it is. Every chapter has a paragraph on how a strong answer sounds. The common thread in Part 1: say the hard part before you draw, calculate before you add a box, and ask "how would I know?" for every promise. The format, the timing and typical traps get their own chapter at the end of Part 3.

## Checkpoint

It comes at the end of Part 3: timed designs of 45 minutes for problems you haven't seen, an attack on your own result, and a plan for moving from one scale to the next. Until then, the sheets that you fill in before each case study are your checkpoint. Compare the first one with the sixth.
