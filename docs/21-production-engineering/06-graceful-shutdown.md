---
title: "The shop closed before the sign was turned around"
sidebar_label: Graceful shutdown, end to end
description: "A server that stops politely still loses 100 requests per deployment, because nobody has told the others yet. Six ways to stop, measured in a real Kubernetes, the two clocks that start at the same moment, why kept connections need something else than new ones, and the two seconds in the kubelet's source."
---

# The shop closed before the sign was turned around

*This story is constructed. The numbers are measured below.*

Every deployment costs a few customers their order. The team finds the reason quickly: the program has no code for `SIGTERM`, so it dies in the middle of its work. They add `http.Server.Shutdown`, just as [Module 5](../05-go-concurrency/10-graceful-shutdown.md) teaches it. No request is cut off any more. All of them are finished properly, and the program ends with code 0.

At the next deployment, 100 requests fail instead of 158.

The program now does everything right, and it does it **too early**. It locks the door the moment the letter arrives. But outside, the sign still says "open", and people keep walking up to it.

:::tip[Predict first]
Three instances are replaced one after the other. 200 requests per second, each takes 200 ms.

(a) The program calls `Shutdown` as soon as the signal arrives. How long do *new* requests still come in after that? (b) Clients that keep their connections: when do they stop using the old instance? (c) `preStop` waits for 25 seconds, the longest request takes 8, and the grace period is 30. Which requests are cut off?
:::

## Two clocks start at the same moment

When Kubernetes ends a pod, two things happen *at the same time*. **[Guaranteed]** The documentation [says it in one sentence](https://kubernetes.io/docs/concepts/workloads/pods/pod-termination/): while the kubelet begins to stop the pod, the control plane takes it out of the list of addresses. Nobody waits for anybody.

```mermaid
sequenceDiagram
    participant C as Control plane
    participant K as Kubelet
    participant R as Routing
    participant P as Your program
    C->>K: the pod shall end
    C->>R: the address is gone
    K->>P: SIGTERM, at once
    Note over R,P: requests still arrive here
    R->>R: 0.1 to 1 s later: updated
    Note over R,P: open connections stay
```

`k3slab` measures how long it takes until the last request arrives after the signal. For three instances:

| | The last request came after |
|---|---:|
| from clients that open a new connection each time | 1,018 ms, 875 ms, 839 ms |
| from clients that keep their connections | **until we closed them** (4,998 ms) |

So the answer to "when has everybody heard it?" is: about a second for new connections, *in a cluster with one node that has nothing else to do*. And for open connections: never. The routing decides where a connection goes when it's opened. After that, it isn't asked again.

## Six ways to stop

All three instances are replaced one by one, and the lab counts what clients see. 4,400 requests for each kind of client:

| The program … | New connection each time | Kept connections |
|---|---:|---:|
| has no code for SIGTERM | **158** | 63 |
| calls `Shutdown` at once | **100** | 17 |
| serves on for 5 s, then `Shutdown` | 0 | 0 |
| `preStop` waits 5 s, then `Shutdown` | 0 | 0 |
| `preStop` waits 5 s, no code for SIGTERM | 0 | **41** |
| requests of 3 s, `preStop` 5 s, grace period 5 s | 0 | **195** |

**First line:** requests are cut in the middle, and new ones are refused.

**Second line:** nothing is cut any more. But 69 requests were refused, because nobody was listening, and 31 waited until their timeout, because the address didn't exist any more. (In six runs, there were between 66 and 156 failures.) With 40 instances under the same load, and ten deployments a day, that's over 13,000 failed requests per day, from a program that ends "gracefully".

**Third and fourth line:** the solution is to do *nothing* for five seconds. The program serves on as if the signal hadn't arrived, until everybody knows. Then it stops. (In two of five runs, a single request out of 4,400 still got no answer with the third line, and none with the fourth. That may be chance. But measure more than once before you say "zero".) Both ways are equal. `preStop` is one line in the manifest and works for programs that you didn't write:

```yaml
lifecycle:
  preStop:
    sleep: { seconds: 5 }
```

**Fifth line:** that's why the wait alone isn't enough. After five seconds, no new connections come in, but the open ones are still in use. `Shutdown` closes the idle ones and tells the others with the next answer that it's the last one (`Connection: close`). Without it, the process dies, and 41 clients find a dead line.

**Sixth line:** the wait eats up the time that you need for finishing. New connections stopped coming long before. But on the kept ones, requests came in until the end of the wait, and those were cut off.

You need all three: **wait, then finish, and enough time for both.**

## The budget

The grace period begins *before* `preStop`, and it doesn't care what the time is used for. It's best to look at this in the [source of the kubelet](https://github.com/kubernetes/kubernetes/blob/v1.37.4/pkg/kubelet/kuberuntime/kuberuntime_container.go#L864), in the function `killContainer`. **[Implementation detail, Kubernetes 1.37.4]** Shortened:

```go
if containerSpec.Lifecycle.PreStop != nil && gracePeriod > 0 {
    gracePeriod = gracePeriod - m.executePreStopHook(…)
}
// always give containers a minimal shutdown window
if gracePeriod < minimumGracePeriodInSeconds {       // 2
    gracePeriod = minimumGracePeriodInSeconds
}
err := m.runtimeService.StopContainer(ctx, id, gracePeriod)
```

In our last line, the grace period was 5 seconds, and the wait took all of them. Two seconds remained as a gift. A request that came in at the end of the wait needed three. So 195 of them were cut off, although the program did everything right.

> wait + the longest request + closing (pool, telemetry) + a reserve ≤ grace period

For the usual 30 seconds: 5 + 15 + 3 leaves 7 in reserve. If your longest request takes 25 seconds, 30 is too little. And check the other direction too: a grace period of 10 minutes means that a stuck instance holds up the deployment for 10 minutes.

## Who else knows your address?

In the lab, there's one list: the routing on the node. In production, there are more, and each has its own delay. The wait has to be longer than the *slowest*:

| Who | Learns about it | Typical delay |
|---|---|---|
| Routing in the cluster | from the control plane | 0.1–1 s, more with thousands of services |
| Load balancer in front of it | from a controller, or from its health check | up to interval × failures, e.g. 10 s × 3 |
| Clients that look it up in DNS | when they ask again | the TTL, and some never ask |
| Clients with open connections | when the server closes them | you decide |
| gRPC clients with a list of addresses | when the list is refreshed | seconds to minutes |

Load balancers have a second time, for "how long do I wait for open requests?". At AWS, it's [300 seconds by default](https://docs.aws.amazon.com/elasticloadbalancing/latest/application/edit-target-group-attributes.html). That's harmless as long as your program doesn't need to wait for it. It's bad if your *deployment* waits for it, 40 times one after the other.

**[Common practice]** Measure this time instead of guessing it. Log the moment of the signal, and when the process ends, log when the last request arrived. This is one line per instance, and after a week, you know the slowest value of your real environment. In the lab, it's the line that begins with `LAST`.

## Not every process is a server

"Finish what you've begun, and take nothing new" is right for all of them. But the details differ:

| | At SIGTERM | Trap |
|---|---|---|
| HTTP server | wait, `Shutdown`, close the pool | see above |
| Consumer of a queue | **stop fetching at once**, finish, confirm | a wait is useless here: nobody sends, *you* fetch |
| Job that runs for 40 minutes | save the position, give the job back | a grace period of 40 minutes |
| Open streams, WebSockets | close them one by one, spread over time | [all come back at once](../20-system-design/18-chat.md) |
| Leader with a lock | stop working, **then** give the lock back | otherwise the next one waits until it expires |

The third line is the most important one. **A process that can't stop within a minute is a process that you can't deploy.** Cut the work into pieces of a few seconds and remember after each one how far you've come ([Module 14](../14-messaging/06-consumers.md)). Then the signal is no longer special.

The last line is cheap and often forgotten. A leader that gives its lock back is replaced within milliseconds. If it just disappears, the others wait until the lock has expired, for example 15 seconds, and that happens at each deployment.

## And if nobody says goodbye?

Everything here is about the *planned* end. A power failure, a full memory and `kill -9` don't send a signal. So whatever happens in these 30 seconds must not be **necessary**. If data is lost when the shutdown is skipped, then the data was already in danger before.

There's a school that takes this to the end: [crash-only software](https://www.usenix.org/conference/hotos-ix/crash-only-software) has *no* clean way to stop. It's always killed, and it's always able to start again. This has an advantage: the start after a crash is tested daily. I'd put it like this: **a clean shutdown saves your customers an error. It mustn't be the thing that saves your data.**

A good test for this is simple. Kill an instance with `SIGKILL` during your load test. A few requests fail. Is anything else wrong afterwards?

## Put it into a test

The code for stopping runs once per deployment, and nobody looks. In most services, it's the least tested code of all. The test is short:

1. Start the program in its real image. A shell in front of it swallows the signal ([Module 2](../02-operating-systems/09-signals-and-process-lifecycle.md)).
2. Send load, with new and with kept connections. Send `POST`, because Go's client repeats a failed `GET` on its own and hides the mistake.
3. `docker stop`. Count the failed requests, look at the exit code and at how long it took.
4. The number has to be **0**. Not "few".

This finds the shell in the image, the forgotten `Shutdown`, the pool that's closed too early, and the handler that takes 40 seconds. It doesn't find the wait, because there's no routing in Docker. For that, there's `k3slab`, or your test cluster.

## What breaks this design?

- **A sidecar ends first.** The proxy next to your program gets the signal as well and is faster. For the next five seconds, your program can't reach its database. **[Guaranteed]** Since containers of the kind [sidecar](https://kubernetes.io/docs/concepts/workloads/pods/pod-termination/) exist, Kubernetes ends them after the main container. Older setups without them need a wait there too.
- **The readiness check fails at the signal, and the program waits for that.** That's the old recipe, from Module 3. For Kubernetes, it isn't necessary, because the pod is taken out anyway. For a load balancer with its own health check, it's still the only way.
- **Autoscaling.** The same thing happens each time the load falls, and not only at a deployment. Nobody is looking at the graph then.
- **The whole node ends.** All pods on it get the signal together. A cheap (*spot*) machine at AWS gives you [two minutes](https://docs.aws.amazon.com/AWSEC2/latest/UserGuide/spot-instance-termination-notices.html). A grace period of ten minutes isn't worth anything there.
- **A client whose connection lives for days.** It has the old instance until this one says goodbye. Give connections a maximum age, a few minutes with some chance in it. Then deployments aren't the only moment at which the load is spread.

## Experiment

```bash
cd projects/labs
# about 55 seconds, needs Docker
go run ./21-production-engineering/k3slab stop
```

1. Change `WAIT=5` in the third way to 0, then to 1. From which value on is nothing lost? Would you take exactly this value?
2. Give the last way a grace period of 9 instead of 5. Calculate first: will 3-second requests survive?
3. In `app/main.go`, change `POST` to `GET`. Which column gets better, and why is that a bad test?

## Exercises

1. **Calculation.** 60 instances are replaced three at a time. Each waits 10 s, finishes within 15 s, and a new one needs 20 s to start. How long does a deployment take? You deploy eight times a day. What would you change first?
2. **Debugging.** Since the last change, `preStop` waits 20 seconds. Deployments produce *more* errors than before, always for the same endpoint: an export that takes 14 seconds. The grace period is the default. Explain it with numbers.
3. **Design.** A worker converts videos, up to an hour each. You deploy five times a day. Describe what it does at SIGTERM, what it saves, who continues, and what a customer notices.
4. **Decision.** Write down the wait and the grace period for: (a) a small internal API behind the cluster's routing, (b) a public API behind a load balancer that checks every 15 s and needs 2 failures, (c) a consumer whose messages take 200 ms, (d) a server with 20,000 WebSockets.

## Common misconceptions

- **"We call `Shutdown`, so deployments are clean."** 100 failed requests in the lab. You also have to wait until nobody comes any more.
- **"First the pod is taken out of the routing, then it gets the signal."** Both happen at the same time, and the signal is faster.
- **"A longer grace period is always safer."** It only helps those who need it, and it makes a stuck instance expensive.
- **"It's only at deployments."** Also at each scaling, move and repair of a node.

## Interview perspective

"How do you deploy without losing requests?" Most candidates name `SIGTERM` and `Shutdown`. The next question is "and who tells the load balancer?". Say that two things run at the same time, that the signal wins, and that you therefore wait before you stop. Then add up the budget: wait, longest request, closing, reserve, and what happens when it's exceeded. The best answers end with the case in which nobody sends a signal.

## Solution to the prediction

(a) **For about a second**, in a small cluster without any other load. 100 requests failed during that second and shortly after it. (b) **Never by themselves.** They used the old instance until it closed the connections, in our case after 5 seconds. (c) **The late ones on kept connections.** After the wait, 30 − 25 = 5 seconds remain. A request that takes 8 seconds and came in during the last 3 seconds of the wait doesn't make it. Everything that began earlier does, and that makes the fault so hard to find: it only hits a few, and only slow ones.

## Summary

A pod that ends gets its signal and is taken out of the routing at the same moment, and the signal is faster. So first serve on until the slowest list has been updated, then stop with `Shutdown`, which also says goodbye to the open connections. Both together, plus a reserve, have to fit into the grace period, because `preStop` is paid from the same budget. Consumers stop fetching, long jobs are cut into pieces, and leaders give their lock back. Test it with load in CI, the number is zero, and make sure that nothing is lost if none of it happens.

## Further reading

- [Termination of Pods](https://kubernetes.io/docs/concepts/workloads/pods/pod-termination/) — Kubernetes (type: documentation). The order of all steps. Read it with a pencil and draw the two clocks.
- [`killContainer`](https://github.com/kubernetes/kubernetes/blob/v1.37.4/pkg/kubelet/kuberuntime/kuberuntime_container.go#L864) — Kubernetes 1.37.4 (type: source). 60 lines. Find out what happens if `preStop` takes longer than the grace period.
- [Graceful shutdown in Kubernetes](https://learnk8s.io/graceful-shutdown) (type: article with drawings). The way of a change through the control plane, step by step.
- [Crash-Only Software](https://www.usenix.org/conference/hotos-ix/crash-only-software) — Candea and Fox, 2003 (type: paper). Six pages that ask whether you need any of this.
