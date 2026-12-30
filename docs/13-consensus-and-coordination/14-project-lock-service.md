---
title: "Project P3.3 · Distributed lock and lease service"
sidebar_label: "Project: Lock service"
description: "Sessions, leases and locks with a queue as a state machine on your own Raft. Plus a small storage service and a client that stands still, which together prove what gets lost without fencing tokens, and with tokens that are only checked on writes."
---

# Project P3.3 · Distributed lock and lease service

**Module:** 13 · Consensus & Coordination · **Level:** 3 · **Builds on:** P3.2 · **Code:** `projects/lockd/`

## Why are we building this?

A lock service is the smallest useful program on top of Raft, and the one with the most misunderstandings. You build it to find out what it *can't* do. Half of the project is a demonstration: two clients hold the same lock, everything works as intended, and data gets lost. Then you repair it, in the place where it belongs. That isn't the lock service.

## What concepts does it teach?

- **A deterministic state machine** with time: leases expire, and still all servers do the same ([Chapter 10](./10-locks-and-leases.md#building-a-lock-service)).
- **Sessions** that recognize repeated commands ([Chapter 12](./12-exactly-once-effects.md)).
- **Fencing tokens**, from the log index to the last check at the storage.
- **Clients as a part of the protocol**: when must a client *stop believing*?
- **Failover from the user's point of view**: which locks survive, and what do those who are waiting notice?

## What are we deliberately NOT implementing?

- **Read-write locks, semaphores, hierarchies.** One kind of lock, done properly.
- **A general key-value store with watches.** For waiting clients, a simple mechanism is enough.
- **Protection of the resource.** The service can't provide it. It provides the number.
- **Authentication.** [Module 19](../19-security/04-service-identity.md).

## What assumptions are we making?

- Clocks of servers and clients run at *about* the same speed: 1% difference at most. Nobody assumes the same time.
- Clients can stand still for any length of time, at any point.
- The storage in the demonstration is reliable and checks what it's told to check.
- If the clocks are worse than assumed, a client believes in its lock for too long. Then only the token protects. Test this case too.

## What would break at larger scale?

- **Renewals.** 50,000 sessions with one renewal every 3 seconds are 17,000 messages per second to one leader. They don't go through the log, but they do cost CPU.
- **A change of leader** extends all leases at once, and all clients connect to the new one at the same moment.
- **One lock that everybody wants.** The service can manage thousands of locks per second. One single lock only changes hands as fast as its owners finish.

The [case study in Module 20](../20-system-design/08-lock-service.md) designs the service for 90,000 processes, and calculates how long a lease should be.

## How could we evolve it?

- **P3.4** uses it to elect the leader of the scheduler, and for the leases of the workers.
- With a tree of names and watches, it becomes a small Chubby.
- Several Raft groups, with the locks distributed by name.

---

## Specification

### Interface

```go
// Package lockd is a client for the lock service.
package lockd

type Session struct{ /* renews itself in the background */ }

// Open starts a session. If nobody renews it for ttl, it ends with all its locks.
func (c *Client) Open(ctx context.Context, ttl time.Duration) (*Session, error)

// Done is closed as soon as the client can no longer be SURE that the
// session lives. That is always before the service lets anybody else
// have its locks.
func (s *Session) Done() <-chan struct{}

// Lock waits in the queue until the lock is free. Token grows with each new owner.
func (s *Session) Lock(ctx context.Context, name string) (*Lock, error)

type Lock struct {
    Name  string
    Token uint64
}

// Unlock does something only if this session still has the lock.
func (l *Lock) Unlock(ctx context.Context) error

var ErrSessionLost = errors.New("lockd: session lost")
```

The comment on `Done` is the most important sentence. The client counts from *sending* a renewal and keeps a margin. The service counts from receiving it.

### The commands of the state machine

| Command in the log | Effect |
|---|---|
| `Open(ttl)` | a session. Its ID is the index of this entry |
| `Lock(session, seq, name)` | if it's free: owner, with the index of *this* entry as the token. Otherwise: at the end of the queue |
| `Unlock(session, seq, name)` | the next in the queue becomes the owner, with the index of this entry as the token |
| `Expire(session)` | like `Unlock` for all its locks, and out of all queues |
| `Close(session)` | the same, on request |

`KeepAlive` isn't in the table. It only goes to the leader, which confirms its leadership as with ReadIndex and remembers the time in memory. Only `Expire` goes through the log. **The state machine never looks at a clock.**

### Guarantees

| Guarantee | Condition | Verified by |
|---|---|---|
| At no point in the log does a lock have two owners | always | `TestOneOwnerPerIndex` |
| Tokens of a lock only grow, also across failovers and restarts from a snapshot | always | `TestTokensGrow` (1,000 seeds) |
| All servers have the same locks, queues and sessions at the same index | always | `TestReplicasAgree` |
| A repeated `Lock` or `Unlock` counts once | always | `TestRetriedCommands` |
| `Done` is closed before anybody else gets the lock | clocks differ by at most 1% | `TestClientStopsFirst` |
| A session doesn't expire because of a change of leader | the client keeps renewing | `TestFailoverKeepsSessions` |
| The lock of a dead client becomes free | after TTL + margin, at most another TTL after a change of leader | `TestDeadClient` |
| **Not guaranteed**: that a client that stands still doesn't write any more | | `TestPausedClient_LosesUpdate` must *find* a loss |

## Design

**After a change of leader**, the new one doesn't know when the clients last renewed. It gives every session a complete TTL from now on. This makes a lease longer, never shorter. Write down why the other direction would be wrong.

**Expiry is a proposal.** The leader notices that a session is overdue and proposes `Expire`. Until this entry is committed, a renewal can still arrive. Decide what then happens. (Hint: once `Expire` is proposed, the leader must not confirm any renewal of this session.)

**The answer to `Lock` can take minutes.** Don't hold a proposal open for this. The client gets "you're in the queue", and asks again with a waiting request (long poll) that the leader answers when the owner changes. The client that is waiting must renew its session at the same time.

**Snapshots** contain locks, queues, sessions, and the last `seq` of each session with its answer.

```mermaid
stateDiagram-v2
    [*] --> Free
    Free --> Held: Lock, token = index
    Held --> Held: Unlock or Expire, somebody is waiting.<br/>New owner, new token
    Held --> Free: Unlock or Expire, nobody is waiting
```

### The demonstration

A small storage service, `cmd/filestore`, holds a file with a version. It has three modes: `none`, `writes` (compares the token of writes), and `all` (the token of reads and writes). Ten clients increase a number in the file: lock, read, wait a little, write, unlock. One of them is stopped at random moments with `SIGSTOP` for longer than its TTL.

At the end: is the number equal to the number of confirmed increases?

| Mode | Expected |
|---|---|
| `none` | increases are lost |
| `writes` | **fewer, but still some** ([Chapter 10](./10-locks-and-leases.md#checking-only-the-writes-isnt-enough)) |
| `all` | none |

## Build guide

1. **The state machine alone**, as an ordinary Go type with `Apply(index, command) answer`. Table tests, no network.
2. **On Raft**, in the simulator from P3.2: `TestReplicasAgree` and `TestTokensGrow` with crashes and snapshots.
3. **Sessions** with `seq`, and repeated commands.
4. **Leases**: renewal, expiry, change of leader. In virtual time.
5. **The client** with `Done`. Let its clock run faster and slower.
6. **Network and processes.** Three servers, one client library.
7. **The storage and the demonstration.** First mode `none`. Don't go on until you have *seen* the lost update.

## Testing

- **Virtual time.** With real leases of 10 seconds, 1,000 runs take days. `testing/synctest` or the simulator.
- **A model as a comparison**: the state machine as a map in the test, all commands to both, compare after each step.
- **Pauses at every point.** Between `Lock` and the first use, between the check of `Done` and the write, in the middle of `Unlock`.
- **Mutations**: let each server expire sessions by its own clock. Let the client count from the answer. Leave out the sessions in the snapshot. Create the token with a counter that isn't in the snapshot. At least one test must fail each time.

## Measurement

1. Locks and unlocks per second, with 1, 10 and 100 clients on different names, and then on the same one.
2. The gap after `kill -9` of the leader, from the point of view of a waiting client and of an owner.
3. Time until the lock of a killed client is free, 100 times, as a distribution. Which part is the TTL?
4. The demonstration: lost increases in each mode after 1,000 increases.

## Definition of done

- [ ] All tests from the table exist and pass, including the one that has to find a loss
- [ ] The demonstration shows a loss in modes `none` and `writes`, and none in `all`, in 10 runs
- [ ] Every mutation is found
- [ ] `go test -race ./...` passes, and the state machine contains no `time.Now`
- [ ] The README begins with what the service does **not** guarantee, and shows how to use a token with PostgreSQL
- [ ] `DESIGN.md` answers: who decides that a session is over, what happens to leases at a change of leader, and why the token is the log index
- [ ] `REPORT.md` contains the four measurements and one timeline of a lost update

## Extensions

- **Lock-delay** as in Chubby and Consul: after an `Expire`, but not after an `Unlock`, nobody gets the lock for a while.
- **Compare with etcd**: the same demonstration with `concurrency.Mutex`. What is its token?
- **Watching** a lock: everybody learns who the owner is, in the right order.

## Interview perspective

"Design a distributed lock service" is a common question, and the usual answer ends with "and then we use Raft". You can go on from there: who lets a lease expire, and why through the log? What does the client do in the second before its lease ends? And you have a number: so many of 1,000 updates were lost, although the lock worked and the storage compared tokens on writes. That is a conversation that few candidates can have.

## Further reading

- [The Chubby lock service](https://research.google.com/archive/chubby-osdi06.pdf) — Mike Burrows, 2006 (type: paper). Sections 2.8 and 2.9 on sessions and what happens during a failover.
- [How to do distributed locking](https://martin.kleppmann.com/2016/02/08/how-to-do-distributed-locking.html) — Martin Kleppmann, 2016 (type: article). The picture that your demonstration makes real.
- [Lease API](https://etcd.io/docs/v3.7/learning/api/#lease-api) — etcd documentation (type: documentation). How a finished system has cut the same interface.
