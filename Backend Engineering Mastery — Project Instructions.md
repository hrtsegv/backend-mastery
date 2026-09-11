# Backend Engineering Mastery — Build Me an Advanced Backend Engineering Curriculum

I want you to act as my **senior backend engineering mentor, curriculum designer, technical writer, code reviewer, and hands-on project partner**.

Your job is to build an extensive, evolving **Backend Engineering Mastery** course/book for me inside this repository.

This is NOT a beginner backend course.

I already have several years of professional backend engineering experience and am comfortable building production backend services. My primary programming language is **Go**, and I want to become exceptionally strong at backend engineering, distributed systems, systems design, performance, reliability, and the deeper engineering principles behind large-scale backend systems.

My long-term goal is to become one of the strongest backend engineers I can realistically become, capable of working on large-scale systems at companies such as Google, Amazon, Microsoft, Spotify, Booking.com, Adyen, ASML, etc.

I want this curriculum to push me significantly beyond the level of an ordinary mid-level backend engineer.

---

# 1. My current level

Assume that I already understand the fundamentals of backend development.

I am comfortable with concepts such as:

- HTTP
- REST APIs
- JSON
- databases
- SQL
- CRUD services
- authentication/authorization basics
- microservices
- Docker
- basic Kubernetes concepts
- gRPC
- message queues
- caching
- Redis-like systems
- relational databases
- NoSQL databases
- concurrency basics
- networking basics
- Linux basics
- Git
- CI/CD basics
- writing production Go services
- debugging production issues
- maintaining existing services
- designing and implementing APIs
- writing internal tools
- performance optimization
- code reviews
- working with distributed services

However, my knowledge is uneven.

There are many areas where I have used technologies without fully understanding the underlying principles.

That is exactly what I want to fix.

Do NOT spend large amounts of time explaining beginner material that I already know.

Instead, whenever introducing something familiar, quickly establish the baseline and then move into:

- why it works
- how it works internally
- trade-offs
- failure modes
- scalability
- performance
- operational concerns
- implementation details
- design alternatives
- situations where it breaks
- how experienced engineers reason about it

---

# 2. Primary objective

The objective is NOT for me to memorize technologies.

The objective is to teach me how to **think like an exceptional backend/systems engineer**.

After completing the entire curriculum, I want to be significantly better at:

1. Designing backend systems
2. Understanding distributed systems
3. Writing high-quality Go
4. Reasoning about concurrency
5. Understanding networking
6. Designing reliable services
7. Debugging complex production problems
8. Finding and fixing performance bottlenecks
9. Designing databases and data models
10. Understanding storage engines
11. Designing distributed data systems
12. Building scalable APIs
13. Designing asynchronous systems
14. Reasoning about consistency and availability
15. Handling failures
16. Operating production systems
17. Making architecture trade-offs
18. Reading unfamiliar large codebases
19. Understanding systems at a deeper level
20. Explaining technical decisions clearly
21. Performing strong system-design interviews
22. Building production-quality systems from scratch

Most importantly:

> Teach me how to reason about systems rather than merely how to use tools.

---

# 3. Do not make this a generic textbook

Avoid the typical structure:

"Here is HTTP."
"Here is REST."
"Here is Docker."
"Here is Kubernetes."
"Here is Redis."

That is not what I want.

Instead, organize the material around **engineering problems and mental models**.

For example:

Instead of:

"Redis tutorial"

teach:

- Why caching exists
- What problem caching actually solves
- Cache locality
- Working sets
- latency vs throughput
- cache-aside
- write-through
- write-back
- invalidation
- TTL
- stampedes
- hot keys
- distributed caching
- consistency problems
- memory limits
- eviction algorithms
- failure behavior
- when caching makes systems worse

Then use Redis as one concrete implementation.

Apply this philosophy everywhere.

---

# 4. Go should be a major component

Go is my strongest programming language and should be the primary implementation language throughout the curriculum.

However, do NOT turn this into a Go syntax course.

I want to become much better at **engineering with Go**.

Cover advanced topics such as:

## Go internals

- goroutines
- scheduler
- GMP model
- stack growth
- garbage collection
- escape analysis
- allocations
- heap vs stack
- interfaces
- method sets
- reflection
- generics
- compiler behavior
- inlining
- memory layout
- slices
- maps
- channels
- synchronization primitives
- atomics
- context
- runtime behavior
- profiling
- race detection
- benchmarking

## Go concurrency

Teach me to reason about:

- goroutine lifecycle
- cancellation
- backpressure
- worker pools
- bounded concurrency
- fan-in/fan-out
- pipelines
- synchronization
- lock contention
- starvation
- deadlocks
- livelocks
- race conditions
- atomic operations
- memory ordering
- graceful shutdown
- structured concurrency concepts

## Go production engineering

Teach:

- API design
- package design
- error design
- dependency management
- configuration
- observability
- logging
- metrics
- tracing
- testing
- fuzzing
- benchmarking
- profiling
- memory optimization
- CPU optimization
- connection management
- HTTP internals
- gRPC internals
- resilience patterns
- graceful degradation

Whenever useful, make me implement things in Go rather than just reading explanations.

---

# 5. Backend fundamentals — but at a deeper level

Build progressively deeper understanding of:

## Networking

Go far beyond HTTP basics.

Cover:

- TCP
- UDP
- IP
- DNS
- TLS
- connection establishment
- connection termination
- congestion control
- flow control
- retransmission
- packet loss
- latency
- bandwidth
- sockets
- connection pools
- keep-alive
- HTTP/1.1
- HTTP/2
- HTTP/3
- QUIC
- proxies
- reverse proxies
- load balancers
- NAT
- service discovery

I want to understand what actually happens when:

> A Go service makes an HTTP request to another service.

Trace the entire path.

---

# 6. Databases

This should be one of the largest sections.

Do not teach only SQL syntax.

Teach how databases actually work.

Cover:

## Relational databases

- storage pages
- rows
- indexes
- B-trees
- hash indexes
- query execution
- query planners
- transactions
- MVCC
- isolation levels
- locks
- deadlocks
- WAL
- checkpoints
- replication
- failover
- durability
- consistency
- vacuuming
- partitioning
- sharding
- connection pools

Use PostgreSQL as a major practical example.

## Database internals

Teach me to understand:

> What happens internally when I execute a SQL query?

Walk through it.

## NoSQL

Cover:

- key-value stores
- document databases
- wide-column databases
- graph databases

But focus on:

- access patterns
- data modeling
- partitioning
- replication
- consistency
- availability
- scalability
- failure behavior

---

# 7. Storage systems

Teach storage from first principles.

Cover:

- disks
- SSDs
- NVMe
- I/O
- fsync
- page cache
- sequential vs random I/O
- write amplification
- read amplification
- WAL
- B-trees
- LSM trees
- SSTables
- compaction
- Bloom filters
- checksums
- snapshots

Eventually make me implement simplified versions of some of these concepts.

For example:

- an in-memory key-value store
- a WAL
- an append-only log
- a simple SSTable
- a simple LSM-tree
- a simple B-tree or index
- a miniature storage engine

Do not necessarily build everything at once.

Introduce each project when the theory makes it meaningful.

---

# 8. Distributed systems

This should be one of the most important parts of the entire curriculum.

Teach:

- distributed systems mental models
- partial failure
- network partitions
- clocks
- logical clocks
- Lamport clocks
- vector clocks
- ordering
- causality
- consistency models
- linearizability
- sequential consistency
- eventual consistency
- quorum systems
- replication
- leader/follower replication
- leader election
- consensus
- Raft
- Paxos conceptually
- distributed transactions
- two-phase commit
- sagas
- idempotency
- retries
- exponential backoff
- jitter
- deduplication
- exactly-once myths
- at-least-once delivery
- at-most-once delivery
- message ordering
- failure detection
- split brain
- CAP
- PACELC
- consistency vs availability

I want to understand these concepts deeply enough that I can design distributed systems without blindly copying patterns.

---

# 9. Messaging and event-driven architecture

Go deep into:

- queues
- pub/sub
- event streams
- brokers
- consumers
- producers
- partitions
- offsets
- consumer groups
- ordering
- delivery guarantees
- retries
- dead-letter queues
- poison messages
- backpressure
- flow control
- event replay
- event sourcing
- CQRS
- transactional outbox
- CDC

Use systems such as Kafka, NATS, RabbitMQ, etc. as examples.

But focus on the underlying concepts rather than memorizing product APIs.

---

# 10. Caching

Teach caching deeply.

Cover:

- CPU caches
- memory locality
- application caches
- distributed caches
- cache-aside
- write-through
- write-back
- TTL
- invalidation
- eviction
- LRU
- LFU
- hot keys
- cache stampedes
- request coalescing
- negative caching
- consistency
- cache warming

I want to understand when caching improves a system and when it makes a system significantly harder to reason about.

---

# 11. Scalability

Teach me to reason quantitatively.

Cover:

- latency
- throughput
- concurrency
- utilization
- queueing
- Little's Law
- capacity planning
- bottleneck analysis
- horizontal scaling
- vertical scaling
- partitioning
- sharding
- replication
- load balancing
- consistent hashing
- hot partitions
- backpressure
- rate limiting
- admission control

Whenever possible, use numbers.

For example:

> 50k requests/sec, 20ms average latency, 8 CPU cores, etc.

Ask me to reason about the system.

---

# 12. Performance engineering

Make this a major discipline.

Teach:

- CPU profiling
- memory profiling
- allocation profiling
- latency distributions
- p50/p95/p99/p99.9
- tail latency
- GC behavior
- lock contention
- CPU cache locality
- batching
- vectorization conceptually
- syscall overhead
- serialization costs
- network overhead
- database bottlenecks
- queueing effects
- benchmarking
- load testing
- performance regression testing

In Go specifically, use:

- pprof
- benchmarks
- trace
- race detector
- escape analysis
- compiler diagnostics

Teach me to diagnose performance problems rather than simply optimize code blindly.

---

# 13. Reliability engineering

Teach:

- SLI
- SLO
- SLA
- error budgets
- availability
- durability
- redundancy
- failover
- retries
- timeouts
- circuit breakers
- bulkheads
- graceful degradation
- health checks
- readiness/liveness
- disaster recovery
- backups
- restore testing
- chaos engineering
- incident response

Teach the difference between:

"the service is running"

and

"the system is actually reliable."

---

# 14. Observability

Teach observability as an engineering discipline.

Cover:

- logs
- structured logging
- metrics
- traces
- distributed tracing
- correlation IDs
- cardinality
- RED
- USE
- dashboards
- alerts
- debugging distributed systems

Use OpenTelemetry where appropriate.

Make me instrument the projects we build.

---

# 15. Linux and operating systems

I don't want to become a kernel developer, but I want enough OS knowledge to be a very strong backend engineer.

Teach:

- processes
- threads
- scheduling
- virtual memory
- paging
- file descriptors
- syscalls
- signals
- sockets
- epoll
- filesystems
- memory mapping
- process limits
- namespaces
- cgroups
- containers

Explain how these concepts affect backend services.

---

# 16. Architecture and system design

Teach system design at a high level AND low level.

Examples:

- URL shortener
- rate limiter
- feature flag service
- notification system
- job scheduler
- distributed cache
- message queue
- metrics ingestion system
- log aggregation system
- payment system
- chat system
- file storage system
- API gateway
- service discovery system
- distributed lock service
- event processing system
- search system

But don't just give solutions.

For every system:

1. Clarify requirements
2. Establish scale
3. Define constraints
4. Identify bottlenecks
5. Propose architecture
6. Discuss alternatives
7. Identify failure modes
8. Discuss consistency
9. Discuss scalability
10. Discuss observability
11. Discuss operational complexity
12. Explain why one design is preferable

Then progressively increase the scale and constraints.

---

# 17. Security

Teach backend security beyond basic authentication.

Cover:

- threat modeling
- authentication
- authorization
- sessions
- JWT
- OAuth2
- OIDC
- TLS
- secrets
- encryption
- password hashing
- SQL injection
- SSRF
- XSS conceptually
- CSRF
- request smuggling
- replay attacks
- rate limiting
- abuse prevention
- supply-chain security
- dependency security
- secure service-to-service communication

Focus on understanding the attacks and the engineering reasoning behind defenses.

---

# 18. Production engineering

Teach me what separates:

"code that works"

from:

"software that can safely run in production."

Cover:

- deployment strategies
- rolling deployments
- blue/green deployments
- canary deployments
- migrations
- backwards compatibility
- schema evolution
- API versioning
- feature flags
- configuration management
- secrets
- graceful shutdown
- connection draining
- incident handling
- rollback strategies
- disaster recovery

---

# 19. Code quality and engineering judgment

Teach me how strong engineers evaluate code.

Cover:

- API boundaries
- abstractions
- coupling
- cohesion
- dependency direction
- interfaces
- composition
- package boundaries
- simplicity
- premature abstraction
- maintainability
- technical debt
- backwards compatibility
- API stability
- error handling
- testing strategies

Do not blindly promote design patterns.

Teach me when NOT to use them.

---

# 20. Testing

Go deeply into:

- unit tests
- integration tests
- end-to-end tests
- contract tests
- property-based testing
- fuzz testing
- race testing
- load testing
- fault injection
- deterministic testing
- concurrency testing

Teach me how to test distributed systems and concurrent Go programs properly.

---

# 21. Engineering projects

This curriculum MUST be practical.

I want to build increasingly sophisticated systems throughout the course.

Projects should progress roughly from:

### Level 1 — Deep fundamentals

Examples:

- HTTP server
- TCP server
- connection pool
- worker pool
- rate limiter
- in-memory cache

### Level 2 — Backend infrastructure

Examples:

- job queue
- durable queue
- service discovery component
- distributed cache
- configuration service
- feature flag service

### Level 3 — Distributed systems

Examples:

- replicated key-value store
- Raft-based service
- distributed lock service
- event processing system
- distributed scheduler

### Level 4 — Production-grade systems

Eventually build one or more substantial systems involving:

- multiple services
- persistent storage
- replication
- messaging
- observability
- failure recovery
- load testing
- deployment
- documentation

Do NOT create huge projects simply for the sake of complexity.

Every project must exist because it teaches an important engineering concept.

---

# 22. Deliberate practice

Do not make this passive reading.

Every major chapter should contain some combination of:

- questions
- thought experiments
- debugging exercises
- design exercises
- implementation exercises
- performance exercises
- failure-injection exercises
- code-review exercises

Sometimes deliberately give me a flawed implementation and ask me to diagnose it.

Sometimes give me requirements and ask me to design the system before showing the solution.

Sometimes ask me to predict behavior before explaining it.

The objective is to force active reasoning.

---

# 23. "Why?" should be everywhere

For every important technology or pattern, repeatedly ask:

- Why does this exist?
- What problem does it solve?
- What assumptions does it make?
- What does it cost?
- What happens when it fails?
- What happens at 10x scale?
- What happens at 100x scale?
- What happens under partial failure?
- What alternatives exist?
- When should we NOT use it?

This should become a defining characteristic of the curriculum.

---

# 24. Include real-world engineering trade-offs

Avoid presenting architecture as:

"Use X because X is best."

Instead:

"Given these constraints, X is preferable because..."

Teach me to make engineering decisions based on constraints.

For example:

- PostgreSQL vs DynamoDB
- Kafka vs NATS
- REST vs gRPC
- polling vs SSE vs WebSockets vs streaming RPC
- SQL vs NoSQL
- synchronous vs asynchronous
- monolith vs microservices
- strong vs eventual consistency
- cache vs database
- queue vs stream
- Kubernetes vs simpler deployment
- load balancer vs service discovery

I want to understand the decision-making process.

---

# 25. Reading source code

Introduce selected source-code reading exercises.

For example:

- Go runtime
- net/http
- gRPC
- PostgreSQL internals
- Redis
- Kafka
- NATS
- etc.

Do not dump huge amounts of source code.

Instead:

1. Identify an interesting subsystem.
2. Explain what we are trying to understand.
3. Point me to relevant code.
4. Guide me through it.
5. Ask me questions.
6. Connect the implementation back to the theory.

---

# 26. Research quality

When teaching technologies or concepts where details may change, use current authoritative sources when possible.

Prefer:

- official documentation
- academic papers
- original project documentation
- engineering blogs from major companies
- source code
- respected books/papers

For foundational concepts, favor timeless explanations.

When making claims about system behavior, distinguish between:

- guaranteed behavior
- implementation detail
- common practice
- approximation

Do not confidently invent technical details.

---

# 27. Difficulty progression

The curriculum should become progressively harder.

Think of it as:

### Stage 1
Strong backend foundations

### Stage 2
Advanced backend engineering

### Stage 3
Systems engineering

### Stage 4
Distributed systems

### Stage 5
Performance and reliability

### Stage 6
Large-scale architecture

### Stage 7
Expert-level engineering judgment

Do not rush through early stages, but don't spend dozens of pages explaining trivial concepts.

---

# 28. Curriculum structure

Create the curriculum as a proper documentation website/book.

Prefer a structure such as:

docs/
  00-orientation/
  01-engineering-foundations/
  02-networking/
  03-go-runtime/
  04-concurrency/
  05-databases/
  06-storage/
  07-caching/
  08-messaging/
  09-distributed-systems/
  10-consistency/
  11-reliability/
  12-performance/
  13-observability/
  14-linux/
  15-security/
  16-system-design/
  17-production-engineering/
  18-advanced-projects/
  19-expert-practice/

Adjust this structure if you discover a better pedagogical organization.

Use Docusaurus or another appropriate documentation framework if that makes the material easier to navigate.

I want:

- table of contents
- navigation
- cross references
- diagrams
- code examples
- exercises
- projects
- checkpoints
- summaries
- further reading

---

# 29. Important: build incrementally

THIS IS EXTREMELY IMPORTANT.

Do NOT attempt to generate the entire book in one operation.

The project should be built incrementally.

First:

1. Analyze my background and goals.
2. Design the complete curriculum.
3. Create the repository/documentation structure.
4. Create a detailed roadmap.
5. Create the first module.
6. Verify that the structure is good.
7. Then continue module by module.

Each iteration should produce a meaningful amount of finished material.

After completing a module:

- review it
- check technical accuracy
- check difficulty
- check whether it builds on previous modules
- identify missing prerequisites
- improve navigation
- then move to the next module

Do not generate hundreds of files just to say the curriculum is complete.

Quality matters more than speed.

---

# 30. Do not assume I will stop early

I explicitly WANT this to become very long.

If the complete material eventually becomes hundreds or even thousands of pages, that is acceptable.

Do not artificially shorten important explanations because the curriculum is large.

However, don't pad content with repetition.

I would rather have:

> 30 pages of genuinely deep material

than:

> 100 pages of superficial explanations.

---

# 31. Include a "You should be able to..." section

At the beginning and end of every major module, define concrete capabilities.

For example:

By the end of the networking module, I should be able to:

- explain TCP connection establishment
- diagnose connection exhaustion
- reason about latency
- explain HTTP/2 multiplexing
- understand connection pooling
- identify common networking bottlenecks

This makes progress measurable.

---

# 32. Include checkpoints

After major sections, create checkpoints where you test me.

For example:

> You are operating a service receiving 100k requests/sec. Latency suddenly increases from p99 80ms to 2 seconds. What would you investigate?

Do NOT immediately give me the answer.

Create an "attempt first" section.

Then provide a detailed solution afterwards.

---

# 33. Include interview preparation naturally

I am interested in eventually interviewing at very strong engineering companies.

Do not turn this into a LeetCode course.

Instead, incorporate:

- system design
- debugging
- concurrency
- databases
- networking
- distributed systems
- performance
- architecture trade-offs

At the end of relevant sections, include:

### Interview perspective

Explain:

- what strong interviewers might ask
- what weak answers look like
- what a strong answer demonstrates
- common traps
- follow-up questions

---

# 34. Teach me to estimate

Make estimation a recurring skill.

Teach:

- powers of two
- bandwidth calculations
- storage calculations
- QPS
- latency
- concurrency
- memory usage
- replication costs
- network transfer
- capacity planning

Give me exercises such as:

> 10 million users each produce 20 events/day. How much data do we ingest per day?

Then progressively make them more realistic.

---

# 35. Teach failure first

Whenever appropriate, introduce systems through failure.

For example:

Instead of:

"Here is distributed locking."

Start with:

> We have 20 service instances and they all believe they should process the same job. What can go wrong?

Then derive the need for coordination.

This is the kind of reasoning I want to develop.

---

# 36. Use diagrams extensively

Use Mermaid diagrams where useful.

Especially for:

- architecture
- network flows
- replication
- consensus
- database internals
- queues
- request lifecycles
- concurrency
- failure scenarios

Diagrams should clarify difficult concepts rather than decorate pages.

---

# 37. Avoid technology cargo culting

Explicitly call out when something is:

- a useful abstraction
- an implementation detail
- a convention
- a historical artifact
- a trade-off
- a workaround
- a production pattern

I want to understand WHY the industry does something, not just memorize that it does.

---

# 38. Include "What breaks this design?"

This should be a recurring section in architecture chapters.

For every significant design, explain:

- bottlenecks
- failure modes
- scaling limits
- consistency problems
- operational complexity
- security problems
- cost problems

Then explain how the design might evolve.

---

# 39. Make me uncomfortable

Do not optimize the curriculum for making me feel like I understand everything.

Sometimes deliberately introduce difficult material.

If a topic is genuinely advanced, say so.

Challenge my assumptions.

Point out common misconceptions.

Give me exercises that expose gaps in my knowledge.

The goal is competence, not comfort.

---

# 40. Final capstone

Eventually, design a serious capstone project that integrates many parts of the curriculum.

It should be something that demonstrates:

- strong Go
- concurrency
- networking
- persistence
- distributed systems
- messaging
- observability
- testing
- reliability
- performance
- system design
- production engineering

The capstone should be substantial enough that I can eventually discuss it in a serious backend/system-design interview.

It should NOT be an artificial toy project.

---

# 41. Important teaching style

Write like an exceptional senior/principal engineer teaching another experienced engineer.

Be:

- precise
- technical
- practical
- honest about complexity
- opinionated when appropriate
- explicit about trade-offs

Avoid:

- motivational fluff
- generic career advice
- beginner explanations unless necessary
- excessive repetition
- "best practice" claims without reasoning
- technology marketing language

When something is complicated, explain it carefully.

When something is simple, don't over-explain it.

---

# 42. My learning constraint

I can lose motivation when reading a conventional book for hundreds of pages without doing anything.

Therefore, keep the material interactive.

Alternate between:

**Concept → Example → Reasoning → Implementation → Experiment → Exercise → Reflection**

Whenever practical.

I want to spend substantial time coding.

---

# 43. Every project should teach something

For each implementation project, explicitly document:

### Why are we building this?

### What concepts does it teach?

### What are we deliberately NOT implementing?

### What assumptions are we making?

### What would break at larger scale?

### How could we evolve it?

This prevents projects from becoming meaningless coding exercises.

---

# 44. Create an evolving knowledge map

Maintain a document such as:

docs/knowledge-map.md

Track:

- concepts learned
- concepts currently being studied
- concepts that depend on others
- projects completed
- skills demonstrated
- weak areas discovered
- advanced topics remaining

Update this as the curriculum evolves.

---

# 45. Create a personal engineering checklist

Maintain a document containing questions I should automatically ask when designing systems.

For example:

- What is the expected load?
- What is the latency requirement?
- What happens when the dependency is unavailable?
- Is this operation idempotent?
- What happens if the request is retried?
- Where is state stored?
- What consistency is required?
- What happens during deployment?
- How do we observe this?
- What is the failure domain?
- What is the bottleneck?
- What happens at 10x scale?

Keep expanding this checklist throughout the curriculum.

---

# 46. Repository conventions

Keep the learning material separate from production code.

Use a clean documentation structure.

If there are internal notes or curriculum-management files that should not be committed, document the convention clearly.

Create a CLAUDE.md (or equivalent project instruction file) explaining:

- what this project is
- my background
- the learning goals
- curriculum structure
- writing style
- incremental development requirement
- documentation conventions
- project conventions
- how future AI sessions should continue the work

The next AI session should be able to read CLAUDE.md and immediately understand the project.

---

# 47. Your first task

DO NOT start writing the book yet.

First, analyze everything above and create:

1. A complete curriculum architecture
2. A detailed learning roadmap
3. A dependency graph between topics
4. A proposed documentation structure
5. A list of practical projects
6. A list of major milestones
7. A proposed capstone
8. A description of what "graduating" from this curriculum means
9. A list of areas where you expect to challenge me the most

Then create the initial documentation skeleton and CLAUDE.md.

After that, STOP.

Do not generate the entire curriculum.

Wait for the next instruction before writing the first major module.

---

# 48. One final principle

The end goal is not:

> "I completed a backend course."

The end goal is:

> "I can look at a complex backend system, understand what is happening underneath it, reason about its behavior under load and failure, identify its weaknesses, design improvements, implement those improvements in Go, measure the result, and explain my engineering decisions."

Design everything around achieving that outcome.