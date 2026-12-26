---
title: "Project P2.6 · Service discovery with failure detection"
sidebar_label: "Project: Service discovery"
description: "Build a registry that notices by itself which instances are gone: heartbeats, two exchangeable failure detectors, a watch API that never loses a change, and a client that balances requests and keeps working when the registry doesn't."
---

# Project P2.6 · Service discovery with failure detection

**Module:** 11 · Distributed Systems Foundations · **Level:** 2 · **Builds on:** — (ideas from P2.1) · **Code:** `projects/discovery/`

## Why are we building this?

"Which servers offer this service right now?" sounds like a map with a TTL. The first version takes an hour. Then the questions come: an instance is slow and not dead, what now? The registry restarts and knows nobody, are all services gone? A client misses one change and calls a dead address for days. A network problem between the registry and half of the instances: does the registry remove them all, although their clients can reach them perfectly?

In this project, *you* decide who is dead. You will measure how often you are wrong, and build everything so that a wrong decision costs little.

## What concepts does it teach?

- **Failure detection as a trade**, with your own curve of false alarms against detection time ([Chapters 2](./02-failure-models.md) and [7](./07-failure-detection-and-membership.md)).
- **Suspicion separated from reaction**: one detector, several thresholds for several consequences.
- **The sick observer**: a registry that stood still must not judge.
- **A versioned change stream**: snapshot, changes, gaps, restart. It is the smallest form of a replicated log, and you will need it again in Modules 12 to 14.
- **Identity**: why an address isn't an identity ([Chapter 7](./07-failure-detection-and-membership.md#leaving-isnt-dying)).
- **A soft dependency**: clients that survive the loss of the registry ([Chapter 10](./10-designing-for-partial-failure.md)).
- **Load balancing by the client**, with its own view of health ([Module 10](../10-scalability/07-load-balancing.md)).

## What are we deliberately NOT implementing?

- **Several registries.** There is one, and it is a single point of failure *on purpose*: the clients have to be able to live without it. A replicated registry needs Modules 12 and 13.
- **Leader election and locks.** The list is a hint. Your documentation must say so in its first paragraph.
- **Persistence.** After a restart, the registry learns everything again from the heartbeats. Milestone 5 makes sure that this isn't an outage.
- **Gossip.** With one registry, it isn't needed. It is an extension.
- **Authentication.** Everything listens on localhost.

## What assumptions are we making?

- **Instances crash, stand still, and come back.** They don't lie: whoever sends a heartbeat for ID *x* is *x*.
- **Messages get lost, are delayed, and arrive in a different order.** Connections break without notice.
- **The registry can stand still as well**, and doesn't notice it by itself.
- **Clocks aren't compared between machines.** All times come from one process and its monotonic clock.
- **At most a few thousand instances**, one heartbeat per second.

## What would break at larger scale?

- **Heartbeats.** 50,000 instances with one per second are 50,000 requests per second, only to say that nothing has changed. Then send several in one message, or use gossip.
- **Fan-out.** 1,000 changes during a deployment × 10,000 watching clients = 10 million messages. Collect changes for 100 ms, and use relays ([Module 10](../10-scalability/04-horizontal-vs-vertical.md)).
- **One observer** has one view. If its network is bad, everybody looks dead.

The [case study in Module 20](../20-system-design/07-service-discovery.md) designs the registry for 100,000 instances, and shows what clients should do with a list that's wrong.

## How could we evolve it?

- **P3.1** uses this registry to find its replicas.
- [**Module 13**](../13-consensus-and-coordination/13-project-raft.md) replaces the single registry by one with consensus. The API stays the same.
- **P2.5** can use it instead of the member list that is maintained by hand.

---

## Specification

### Interface

```go
// Package discovery finds instances of a service. The result is a hint: an instance on
// the list may be dead, and one that is missing may be alive. Never use it to decide
// who is a leader or who holds a lock.
package discovery

type Instance struct {
    Service string
    ID      string            // random for each start of the process
    Addr    string            // host:port
    Meta    map[string]string // zone, version, weight
}

type State int

const (
    Alive   State = iota
    Suspect       // give it no new work if there are others
    Gone          // removed from the list
)

// Detector judges one instance. It gets all times from outside, so tests need no sleep.
type Detector interface {
    Heartbeat(at time.Time)
    // Suspicion grows with the silence. Its meaning depends on the detector.
    Suspicion(now time.Time) float64
}

func NewTimeout() Detector                 // suspicion = seconds of silence
func NewPhi(window int, min time.Duration) Detector // exponential, see Chapter 7

// Agent runs in the instance: registers it, sends heartbeats, and says goodbye.
func Register(ctx context.Context, registry string, in Instance, opts ...AgentOption) (*Agent, error)
func (a *Agent) Progress()                      // called by the worker loop: "I am really working"
func (a *Agent) Leave(ctx context.Context) error

// Resolver runs in the client and keeps a list up to date.
func Watch(ctx context.Context, registry, service string) (*Resolver, error)
func (r *Resolver) Instances() (list []Instance, age time.Duration) // never blocks
func (r *Resolver) Pick() (in Instance, done func(err error), ok bool)
```

The registry is a program, `cmd/registryd`.

### Protocol

HTTP with JSON is enough. The interesting part is the change stream:

| Request | Answer |
|---|---|
| `PUT /v1/instances/{id}` | registers or renews, with the interval of the heartbeats. The answer contains the epoch |
| `DELETE /v1/instances/{id}` | goodbye: `Gone` at once, without suspicion |
| `GET /v1/services/{name}` | snapshot: all instances, and a **position** (`epoch`, `revision`) |
| `GET /v1/services/{name}/watch?epoch=E&after=R` | a stream of all changes after revision R, one line each. An empty line at least every 5 s as a sign of life |

Three rules make it correct:

1. **Every change gets the next revision**, without gaps. If the client receives 18 after 16, it has lost something, and fetches a new snapshot.
2. **The epoch is random for each start of the registry.** Revision 5 of the new life has nothing to do with revision 5 of the old one. If the epochs differ, the answer is `410 Gone`, and the client begins with a snapshot.
3. **The registry keeps only the last 10,000 changes.** Anyone who asks for something older gets `410 Gone` as well.

### Guarantees

| Guarantee | Under what conditions | Verified by |
|---|---|---|
| A crashed instance is `Gone` after at most the configured time plus one interval | the registry is running | `TestCrashIsDetected` (simulated time) |
| An instance that says goodbye disappears at once | | `TestLeave` |
| After any sequence of changes and broken connections, the client has the same list as the registry | the connection works for 2 s at some point | `TestWatchConverges` (random faults, 100 seeds) |
| No client continues with changes from an earlier life of the registry | registry restarts during a watch | `TestEpochChange` |
| `Instances()` and `Pick()` never wait for the network | registry is gone, slow, or stuck | `TestRegistryIsSoftDependency` |
| Within the first *n* seconds after its start, the registry declares nobody `Gone`, and clients don't replace a full list by a nearly empty one | restart with 100 instances | `TestRestartIsNotAnOutage` |
| A registry that stood still for longer than an interval doesn't judge until it has heard a full round | process stopped with `SIGSTOP` for 10 s | `TestSickObserver` |
| Never more than a configured share of a service becomes `Gone` within a minute | network fault hits 60% of the instances | `TestRemovalLimit` |
| An old heartbeat of a former process doesn't bring back an entry | same address, new ID | `TestOldIdentity` |

**No guarantee:** that an instance on the list is alive. That two clients see the same list at the same time. That a new instance is found within a certain time during a network fault.

## Design

**One goroutine owns the state.** Registrations, heartbeats, the tick of the detector and new watchers are messages to it. Then there are no locks, and the revisions are given out in one place. Measure whether it is enough before you divide it by service.

**Two thresholds.** `Suspect` early, for example after 2.5 intervals. It costs little, because clients only *prefer* others. `Gone` late, for example after 15 seconds. Tie each threshold to its consequence, and write the reason into `DESIGN.md`.

**Self-doubt.** The tick compares the planned with the real time since the last tick. If much more time has passed, *the registry* stood still. In this case, treat all last heartbeats as if they had just arrived. Be careful about the direction: the clock of the detector must be the monotonic one, and on Linux it stands still while the machine is suspended ([Chapter 3](./03-time.md)).

**Limit for removals.** If more than, say, 20% of the instances of a service would disappear at once, the probable reason is the network of the *registry*. Leave them as `Suspect` and raise an alarm. Think about what this means when 60% are really dead: the clients have to notice it by themselves.

**The client has two sources.** The list says who should exist. Its own experience says who answers. `Pick` chooses two at random and takes the one with fewer running requests. An instance that has just refused the connection is avoided for some seconds, whatever the list says. If all are suspected, take one anyway: **an old address is better than none.**

**Slow watchers.** Each has a limited buffer. If it is full, close the connection. The client will come back with its position, or fetch a snapshot. Never let one slow client block the goroutine that owns the state.

```mermaid
flowchart LR
    A[Agent] -- heartbeat --> O((Owner of the state))
    T[Tick] --> O
    O -- revision n+1 --> L[(Last 10,000 changes)]
    L --> W1[Watcher 1]
    L --> W2[Watcher 2]
    W1 --> R[Resolver in the client]
    R -- its own experience --> R
```

## Build guide

1. **Detectors** as pure code with simulated time. Compare your timeout and your φ with `detectlab`: the same numbers must come out for the same heartbeats.
2. **The registry without a network**: owner, two thresholds, revisions. Table tests for each change of state.
3. **HTTP and the agent.** Heartbeats with random variation, so that 1,000 instances don't all send at the same moment. `Leave` at shutdown, before the last requests are finished.
4. **The watch.** First the snapshot with its position, then the stream. Build `TestWatchConverges` *before* you optimize: a proxy that cuts the connection at random points. The typical error is a change between the snapshot and the beginning of the stream.
5. **Restart of the registry.** Epoch, a waiting time at the start, and a client that keeps its old list as long as the new one is suspicious.
6. **Self-doubt and the limit for removals.**
7. **`Pick`** with its own experience and P2C.
8. **The measurements.**

## Testing

- **Simulated time everywhere.** No test may contain `time.Sleep`. `testing/synctest` ([Module 05](../05-go-concurrency/09-time.md)) makes timers and goroutines in one process run in virtual time.
- **The faulty network:** a proxy between agent and registry, and between registry and client. It can delay, lose, cut, and block *one direction*.
- **The comparison test:** a random sequence of registrations, crashes, goodbyes, broken connections and restarts. In the end, the network becomes quiet, and all clients must have exactly the list of the registry. Record the seed. This test will find most of your errors.
- **Real processes:** at least one test with `SIGKILL` and one with `SIGSTOP` and `SIGCONT`, for an instance as well as for the registry.

## Measurement

1. **The curve.** 20 instances behind the faulty proxy: heartbeats every second, 50 ms delay on average, 2% loss, and a pause of 1 to 4 seconds every five minutes. For timeouts of 2, 3, 5, 8 and 15 seconds and for φ = 1, 3 and 8: false alarms per hour, and detection time after `SIGKILL`. Draw it. Mark the points that you chose for `Suspect` and `Gone`.
2. **What does a false alarm cost?** Clients send 500 requests per second to 5 instances. Set `Gone` far too early, and measure errors and p99. Then the same with your two thresholds.
3. **Without the registry.** Stop it for ten minutes, and kill one of the five instances in the meantime. How many requests fail, once with and once without the client's own experience?
4. **Restart** with 1,000 agents and 200 watchers: load on the registry, and the time until all lists are complete again.

## Definition of done

- [ ] All guarantees are verified by the named tests, and `go test -race ./...` passes
- [ ] No test waits in real time, except for those with real processes
- [ ] `TestWatchConverges` passes for 1,000 seeds
- [ ] With the registry stopped, clients work for ten minutes without an error that has to do with it
- [ ] `DESIGN.md` answers: why two thresholds, and why these values? What happens if 60% of the instances really die? Which failure does this design *not* recognize?
- [ ] `REPORT.md` with the curve and measurements 2 to 4, with predictions
- [ ] The first paragraph of the package documentation says what the list may not be used for

## Extensions

- **Ask others.** Before an instance becomes `Gone`, three other instances try to reach it, as in SWIM. Which faults does this repair, and which one (see `swimlab`) not?
- **Two registries without agreement.** Agents report to both, and clients combine the lists. Which guarantees remain valid, and what happens to the revisions?
- **Gossip instead of a registry.** Build SWIM for 50 processes, and compare the load and the detection time.
- **DNS.** Answer `A` and `SRV` queries from the list. What becomes of the revisions, the suspicion and the speed of changes ([Module 03](../03-networking/13-service-discovery.md))?

## Interview perspective

"Design service discovery" is often asked as a question about ZooKeeper. With this project, you can answer from the inside: how detection time and false alarms depend on each other (with your own curve), why the registry must not judge after a pause, how a client notices that it has missed a change, and why its last list is better than no list. Then say where your design ends: as soon as someone wants to choose a leader with it, a different system is needed.

## Further reading

- [SWIM](https://www.cs.cornell.edu/projects/Quicksilver/public_pdfs/SWIM.pdf) — Das, Gupta, Motivala, 2002 (type: paper). For the extension without a registry.
- [Eureka at a glance](https://github.com/Netflix/eureka/wiki/Eureka-at-a-glance) and [Server Self Preservation Mode](https://github.com/Netflix/eureka/wiki/Server-Self-Preservation-Mode) — Netflix (type: docs). A registry that stops removing instances when too many disappear at once.
- [etcd API: watch](https://etcd.io/docs/v3.6/learning/api/) — etcd (type: docs). Revisions, compaction, and what a client must do afterwards. Compare it with your three rules.
