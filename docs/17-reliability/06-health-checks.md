---
title: "The database was away for three seconds, and so were all servers"
sidebar_label: Health checks
description: "Health checks decide which servers get requests and which are restarted, so a check is a switch that can turn off everything. Five designs measured in two faults, one question for each kind of check, and what a balancer should do if all servers claim to be sick."
---

# The database was away for three seconds, and so were all servers

*This story is constructed. The numbers are measured below.*

After an incident in which one server had lost its connection to the database, a team improved the health check. `/healthz` now runs `SELECT 1`. If that fails, the server gets no requests any more. It's reasonable, and it's been reviewed by two people.

A month later, the database switches to its replica. That takes three seconds. During these three seconds, *no* page works any more, not even those that come from memory and need no database at all.

:::tip[Predict first]
Eight instances, 70% of the requests need no database. The database is away for three seconds. How many of these 70% are answered if the *readiness* check asks the database? And if the *liveness* check does?
:::

## A health check is a switch

The word sounds like a thermometer. But something *acts* on the result: the balancer takes the instance away, or the platform ends the process. So the question isn't "is this server healthy?" but: **what happens if the answer is no, and is that better than now?**

There are two kinds of consequences, so there are two checks with one question each:

| Check | If it fails | The question | A good reason to fail |
|---|---|---|---|
| **Readiness** | no new requests | "Would *another* instance do better?" | still starting, about to stop, its own connection is broken |
| **Liveness** | the process is restarted | "Would a *restart* help?" | deadlock, a state that never ends |

Ask both questions about a database that's away. Would another instance do better? No, they all use the same one. Would a restart help? No. So neither check may fail because of it.

## Five designs, two faults

`healthlab` starts eight real instances behind a balancer. Everything runs ten times as fast as in reality. In the first fault, the database is away for all for 3 seconds. In the second, *one* instance loses its connection for good.

| What the check does | DB away: reads OK | Instances left | Restarts | One broken: writes OK |
|---|---:|---:|---:|---:|
| Asks nobody ("I'm running") | 100% | 8 | 0 | **89.1%** |
| Readiness asks the database | **0%** | **0** | 0 | 100% |
| … if none is ready, use all | 100% | 0 | 0 | 100% |
| … at most a quarter may be out | 100% | 6 | 0 | 100% |
| **Liveness** asks the database | **0%** | 0 | **8** | 100% |

The first two rows explain why people have argued about this for years. Both sides are right, each about its own fault. The shallow check doesn't notice that one instance is broken, and every eighth write fails until somebody looks. The deep check finds it, and takes down everything if the fault is a common one.

The two rows in the middle solve it. The check may go deep, but **the balancer doesn't believe it if too many say the same**. If one of eight reports a fault, then it has a problem. If all eight do, the problem is somewhere else, and taking them away can't improve anything.

The last row is the worst. All the processes were ended, although not one of them was broken. After the database had come back, it took another 1.4 seconds until everything ran normally (at ten times the speed). In reality, starting costs more: caches are cold, and Kubernetes waits longer before each further attempt, [10 s, 20 s, 40 s, up to 5 minutes](https://kubernetes.io/docs/concepts/workloads/pods/pod-lifecycle/#restart-policy). So a database failure of one minute can become an outage of ten.

## What belongs in which check

**Liveness: nearly nothing.** An endpoint that answers `200`, and doesn't touch a dependency, a lock of the business logic or the connection pool. It's the last resort against a process that hangs. Kubernetes' own documentation [warns](https://kubernetes.io/docs/concepts/workloads/pods/probes/) that wrongly built liveness checks lead to cascading failures. And ask yourself whether you need one at all: a Go program that panics ends anyway, and is restarted without any check.

**Readiness: what belongs to this instance only.**

- Has it loaded what it needs (settings, caches)?
- Has it received `SIGTERM`? Then no more ([Module 3](../03-networking/12-proxies-and-load-balancers.md#health-checks-and-draining)).
- Is its *own* connection pool working? This is allowed if the balancer has a limit for how many may be out.

**Startup: how long may the start take?** Kubernetes has a third probe for this. While it hasn't succeeded, the other two don't run. Without it, a slow start is ended by the liveness check again and again, for ever.

**All the rest belongs in the monitoring.** "The database is slow" is an alert for a person, and not a reason for a machine to turn something off.

```go
mux.HandleFunc("GET /livez", func(w http.ResponseWriter, r *http.Request) {
	w.WriteHeader(http.StatusOK) // the program can answer. That's all
})
mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
	switch {
	case stopping.Load():
		http.Error(w, "stopping", http.StatusServiceUnavailable)
	case !loaded.Load():
		http.Error(w, "starting", http.StatusServiceUnavailable)
	default:
		w.WriteHeader(http.StatusOK)
	}
})
```

## What the balancer does with it

You choose this, or you inherit it as a default. Look it up:

| | If too many are sick |
|---|---|
| Envoy | below [50% healthy](https://www.envoyproxy.io/docs/envoy/latest/intro/arch_overview/upstream/load_balancing/panic_threshold): uses all ("panic mode") |
| AWS NLB, ALB | if none is healthy: [uses all](https://aws.amazon.com/builders-library/implementing-health-checks/) |
| Kubernetes Service | **no protection.** If no pod is ready, there's no destination |
| Your own client-side balancing | whatever you've written |

The third line surprises many people. In Kubernetes, a readiness check that asks a common dependency is exactly the second row of the table above. **[Implementation detail]**

"If none is healthy, use all" isn't enough on its own. What if 6 of 8 are out, and the last two get the whole load? That's the [next chapter](./07-cascades.md). A limit such as "at most a quarter out" is stricter, and for that you need to know how much capacity you can do without.

### Let the real traffic say it

A check asks an artificial question on a special path. An instance can pass it and still answer every tenth real request with an error. So let the balancer count the results of the real requests ([outlier detection](../10-scalability/07-load-balancing.md#one-server-that-fails-fast)). It finds the instance with the broken connection without any deep check, because it's *worse than the others*. This comparison is what a single check lacks.

**[Common practice]** A shallow check for start and stop, outlier detection for everything else, with an upper limit for both.

## The check itself fails

- **It waits in the same queue.** Under load, the check waits behind 300 requests, and its limit of one second expires. The instance is healthy and fully occupied, and it's taken away. The others get even more. Answer checks on a port of their own, or before the queue.
- **It costs something.** 200 instances × 3 balancers × once per second × `SELECT 1` = 600 queries per second that do nothing. Let a goroutine check every few seconds, and let the endpoint only return the last result.
- **It flaps.** Out after one failure, back after one success: then the instance goes in and out every few seconds. In October 2025, this happened at AWS on a large scale: checks of new load balancer nodes [alternated between failed and healthy](https://aws.amazon.com/message/101925/), although the nodes were fine, and capacity disappeared each time. The engineers' remedy was to switch the automatic system *off*. Afterwards, a limit was announced for how much capacity may be removed by it at once.
- **It checks something else.** Port 8080 answers and port 8443 has the expired certificate.

The defaults of Kubernetes are every 10 seconds, 1 second of time for the answer, and three failures in a row. So a broken instance gets requests for up to 30 seconds. If that's too long, don't shorten the interval to a second, but use the results of the real traffic.

## What breaks this design?

- **Fail open and a really broken version.** If all instances have received a broken release, "use all" is right and useless. This is where a rollback helps, and not a check.
- **The limit is reached by something harmless.** During a deployment, a quarter is out on purpose. If one more breaks now, it stays in. Count both together.
- **Different layers have different opinions.** DNS failover, balancer and platform each check in their own way. The outermost one has the largest switch, and should be the most reluctant.
- **The worker without requests.** A queue consumer (P2.7) has no traffic that you could take away. Its liveness is "I've finished or renewed something within the last n minutes", and that must not fail if the queue is simply empty.

## Experiment

```bash
cd projects/labs
go run ./17-reliability/healthlab     # 11 seconds
```

1. Add a design: readiness asks the database, and the *instance* only reports a failure if it has lasted for 10 seconds. Predict both columns.
2. Two of the eight instances lose their connection, and the limit is "at most a quarter". And with three? Predict the share of failed writes.
3. Look at your own services: which checks do they have, and what do these call? Answer the two questions for each one.

## Exercises

1. **Decision.** For each case: readiness, liveness, or only an alert? (a) The disk is full. (b) The settings couldn't be loaded at the start. (c) The memory is at 95%. (d) The connection to Redis is gone, and Redis is a cache. (e) A goroutine has held the central lock for two minutes.
2. **Design.** The health check for a node of the replicated store (P3.1): when may the balancer take it away, and when should it be restarted? What about a follower that is 5 minutes behind?
3. **Debugging.** Every night at 2:00, all pods are restarted once. In the log: `Liveness probe failed: context deadline exceeded`. The nightly report runs at 2:00. What's the connection, and what do you change? (Not the time of the report.)
4. **Calculation.** A check every 5 s, out after 2 failures, back after 1 success. A server fails 20% of all checks at random. What share of the time is it out? What if 3 successes were needed?

## Common misconceptions

- **"The more a check checks, the better."** The more it checks, the more things can switch off your servers.
- **"If the database is gone, the service is useless anyway."** Then an error message within 5 ms is still better than no connection. And often, it isn't true.
- **"Restarting can't hurt."** It throws away warm caches, open work and the evidence. If all do it at once, it's a second outage.
- **"Kubernetes protects me from that."** For readiness there's no lower limit.

## Interview perspective

"What do you check in the health check?" sounds harmless, and it separates people who've been burned from those who haven't. Ask back: what happens if it fails? Then distinguish both kinds, and tell the story of the database that's away for three seconds. Strong candidates come by themselves to the point that one instance can't judge whether the problem is its own, and that only the balancer sees all of them.

## Solution to the prediction

In both cases **none, 0%**. If readiness asks, the balancer has no instances left, and requests that need no database fail as well. If liveness asks, all eight processes are also restarted, and the outage lasts longer than that of the database. With the check that asks nobody, 100% of the reads were answered.

## Summary

A health check is a switch. Readiness asks "would another instance do better?", and liveness asks "would a restart help?". A shared dependency is the reason for neither. If you still want to look deeper, somebody who sees all instances has to limit how many may be out. Shallow checks for start and stop plus the comparison of real results is a good default. And answer checks before the queue, or load looks like illness.

## Further reading

- [Implementing health checks](https://aws.amazon.com/builders-library/implementing-health-checks/) — David Yanacek, Amazon Builders' Library (type: article). The best text about it, with the failures behind each rule.
- [Summary of the Amazon DynamoDB Service Disruption](https://aws.amazon.com/message/101925/) — AWS, October 2025 (type: postmortem). Look for the section about the Network Load Balancer.
- [Configure Liveness, Readiness and Startup Probes](https://kubernetes.io/docs/tasks/configure-pod-container/configure-liveness-readiness-startup-probes/) — Kubernetes (type: documentation). The settings, one by one.
