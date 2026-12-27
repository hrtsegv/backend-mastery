---
title: "There was no time to automate, because everything was done by hand"
sidebar_label: Operational maturity
description: "A team of six, two years, three rules for its time, and a point from which it can't free itself any more. Which of twelve tasks you automate first, how many people should take turns at being on call, what small releases really change, which numbers you watch, and who a service belongs to."
---

# There was no time to automate, because everything was done by hand

*This story is constructed. The numbers are calculated from stated assumptions.*

In spring, somebody in the team says: "We give out permissions by hand 15 times per week. I could automate that in 12 hours." Good idea. After the release.

In June, one of the six leaves. The successor comes in November. In winter, most of the day goes into requests, restarts and small corrections. In the planning for the next year, a manager asks why new features take three times as long as before, and whether something is wrong with the team.

Nothing is wrong with the team. It crossed a line in August, and nobody saw it.

:::tip[Predict first]
(a) A team has 180 working hours per week. 60 go into work that comes back every week, and it grows by 0.8% per week because the number of users grows. 110 are promised for new features. The rest is used for automating. How does it look after two years? And if one person is missing for five months? (b) What do you automate first: the monthly report (4 hours each time), or the question "where is my order?" (8 minutes, 25 times per week)? (c) You release 100 changes together instead of each one alone. Do you get more failed releases, or fewer?
:::

[Module 17](../17-reliability/12-operability-review.md#a-runbook-for-3-am) has the runbook for one service and asks whether its alarms are bearable. This chapter is about the team, over years.

## The line

Work that's done by hand, comes back, and leaves nothing behind has a name: **toil**. The [definition in Google's SRE book](https://sre.google/sre-book/eliminating-toil/) has a part that's easy to miss: it *grows with the service*. Twice as many customers, twice as many permissions. Your team doesn't grow like that.

So two forces are pulling. Growth adds work every week. Each hour of automating takes a little away, for good. `toillab team` lets them play against each other for two years, with three rules for the team's time:

| Repeated work after 2 years (of 180 h per week), hours for features in total | Starts with 40 h | With 60 h | With 80 h | 60 h, **and one person leaves** |
|---|---:|---:|---:|---:|
| Only new features | 92 h, 12,268 | 137 h, 9,043 | 180 h, 5,819 | 137 h, 8,443 |
| Features first, automate if time is left | 1 h, 11,440 | 28 h, 11,440 | **180 h**, 5,819 | **116 h**, 9,653 |
| A tenth of the time for automating, *first* | 19 h, 13,886 | 29 h, 12,405 | 44 h, 10,306 | 29 h, 11,805 |

<small>Assumptions **[Approximation]**: six people with 30 hours each. 110 hours per week are promised for features. An hour of automating saves three minutes in each week that follows, and less when the easy things are done. The person who leaves is missing for 20 weeks.</small>

**There's a line, and on the other side, you can't get out by yourself.** In the second row, with 60 hours, ten are left for automating. That's just enough to win against the growth. With 80, nothing is left, the repeated work grows, and even less is left. After two years, it takes all of the time.

**From inside, you don't see the line.** Compare the second row in the columns "60 h" and "60 h, and one person leaves". It's the same team, on the same day, with the same plan. In one case, a colleague is missing for five months. Two years later, one team has 28 hours of repeated work per week, and the other 116.

**The third row also has the most time for features**, in every column. A tenth of the time isn't taken *from* the features. It pays for them.

That's why "when we have time" is no plan. Google's teams have [an upper limit of half](https://sre.google/sre-book/eliminating-toil/) for this kind of work, and the reason is the one from the table: left alone, it "can quickly fill 100% of everyone's time". A simple form that works: one of six people, a different one each week, does nothing but that.

And a team on the wrong side needs help from outside: fewer features for a quarter, or two more people for a while. More effort doesn't help.

## What first?

Write down for two weeks what comes back. Then you have a list like this one, and three ways to sort it:

| Task | Minutes each | Hours per week | Hours to build | Pays for itself after |
|---|---:|---:|---:|---:|
| Read the night's error mails | 20 | 2.3 | 10 | 4 weeks |
| Give somebody a permission | 10 | 2.5 | 12 | 5 weeks |
| Answer "where is my order?" | 8 | 3.3 | 16 | 5 weeks |
| Restart the importer | 5 | 0.8 | 4 | 5 weeks |
| Copy a database for tests | 90 | 3.0 | 30 | 10 weeks |
| Release by hand | 60 | 3.0 | 60 | 20 weeks |
| Monthly report | 240 | 1.0 | 24 | 24 weeks |
| Practice losing a region | 480 | 0.6 | 50 | 78 weeks |

<small>Eight of the twelve in the lab.</small>

With eight hours per week for automating, this is what you've saved after a year:

| You begin with | Hours saved |
|---|---:|
| the longest task | 370 |
| the one that takes the most time per week | 647 |
| the one that pays for itself soonest | **797** |

Many teams take the first way, because the long task is the one that people complain about. Nobody complains about eight minutes.

But don't automate right away. First ask three questions, because the cheapest program is the one that you don't write:

1. **Can we stop?** Who reads the monthly report? Leave it out once, and see who asks.
2. **Can those who need it do it themselves?** The customer can look up their order. The colleague gets the permission from a form, with a rule.
3. **Can we repair the cause?** A script that restarts the importer hides a bug, and it will run for three years.

And not everything is about time. The last lines of the table pay for themselves late. You automate them because a person makes mistakes there, at the worst moment ([Chapter 10](./10-several-regions.md#a-runbook-that-you-can-start-twice)).

## How many people take turns?

Few people, and everybody is tired. Many people, and nobody has practice. `toillab rotation` plays two incidents per week of 15 different kinds, some frequent, most rare:

| People | Weeks on call per year | Broken nights per person and year | Has seen this kind in the last 6 months |
|---:|---:|---:|---:|
| 3 | 17 | 14 | 75% |
| 4 | 13 | 10 | 69% |
| 6 | 9 | 7 | 59% |
| 8 | 6 | 5 | 53% |
| 12 | 4 | 3 | 44% |
| 20 | 3 | 2 | **31%** |

The SRE book arrives at [at least eight people](https://sre.google/sre-book/being-on-call/) at one place, or six at each of two places, if two are on call at the same time. For a normal team, five to eight is a good range **[Common practice]**.

If you have fewer, reduce the *nights*, not the people's sleep: which alarm really has to wake somebody up? If you have more, replace the practice. Play an old incident once a month. One person leads, one is on call, and the others watch. At Google, it's called the [Wheel of Misfortune](https://sre.google/sre-book/accelerating-sre-on-call/).

And three small things that cost nothing: a written handover at the end of the week, the morning after a broken night is free, and new people come along for two weeks before they're alone.

## What do small releases change?

Everybody says that small releases are better. `toillab releases` checks it with 1,000 changes, of which 2% are faulty. It's the same 21 faulty ones in each line:

| Changes in one release | Releases | Fail | Share | Search for the cause, each time | A good change waits |
|---:|---:|---:|---:|---:|---:|
| 1 | 1,021 | 21 | **2%** | 0 min | 0 min |
| 5 | 221 | 21 | 9% | 59 min | 54 min |
| 20 | 71 | 21 | 29% | 100 min | 0.6 days |
| 100 | 31 | 21 | **68%** | 140 min | 3.1 days |

**Small releases don't make fewer mistakes.** The number of failures is the same everywhere. What changes is everything around them. With one change, you know at once which one it was. With 100, you search for more than two hours, and 99 good changes go back together with the bad one, and wait.

There's a second effect that isn't in the table. If 68% of the releases fail, people become afraid of releasing. They add approvals and release less often. Then the packages get larger.

## Numbers for a team

[DORA](https://dora.dev/guides/dora-metrics/) has studied for more than ten years which teams deliver well, and works with five numbers: how long a change needs until it's live, how often you release, how fast you're back after a failed release, how many releases fail, and how many are unplanned repairs. Their result is that fast *and* stable go together for most teams. It isn't a choice.

But each number alone can be improved cheaply:

| Number | The cheap way to improve it | What you see it by |
|---|---|---|
| Few failed releases | release once a month | waiting time rises |
| Many releases per day | split a change into five without a reason | nothing else gets better |
| Few incidents | don't report them | customers call first |
| Fast repair | mark it as solved, and open a new one | the same cause three times |
| Few alarms | raise the threshold | incidents found by customers |

So use several that pull against each other. Use them to compare a team *with itself* last quarter, never with another team. And add the two numbers from this chapter: hours of repeated work per week, and broken nights per person. They're the ones that warn you before the line.

## Who does it belong to?

Take five services at random and ask in the chat: "Who's responsible for this?" Measure the time until the first *right* answer. For at least one, you'll probably hear "Ada built it, but Ada has left".

A service without an owner isn't stable. It's only quiet. Its certificate has a date, its libraries have holes, and its database runs out of numbers one day. So there's one list, with one *team* for each service (not a person), and whoever owns it answers four questions: who's called at night? Who may say no to a change? Who pays the bill? Who switches it off when nobody needs it any more?

And who runs what the developers have built? Three models, and none is right for everybody:

| Model | Works well if | Breaks if |
|---|---|---|
| The team that builds it, runs it | a team has 1 to 5 services and enough people | 6 people have 40 services |
| … on a platform that another team offers | many teams need the same things | the platform team becomes a ticket desk |
| A specialized team runs it | few, large services with high demands | it has to take everything, and may not give anything back |

The third model needs two rights, or it becomes a place for unloved work: a [check at the entrance](../17-reliability/12-operability-review.md), and the right to give a service back if it causes too much toil.

## What breaks this design?

- **The hero.** One person repairs everything, always, faster than all others. It's great until their holiday. Measure how many incidents were solved *without* them.
- **Automation takes away the practice.** The easy cases disappear, and only the hard ones are left, for people who haven't done it by hand for a year. Lisanne Bainbridge described this for [power plants and factories in 1983](https://ckrybus.com/static/papers/Bainbridge_1983_Automatica.pdf). So practice by hand what the program normally does.
- **Nobody sees the work.** Repeated work isn't in any plan, so it doesn't exist, and whoever does the most of it seems to deliver the least.
- **The tenth is the first thing that's cut.** In a quarter with a deadline, always. Write down what it costs: the table above is an argument.
- **Every automation is a program.** It has an owner, a test and an alarm, or it becomes the thing that has to be restarted by hand.

## Experiment

```bash
cd projects/labs
# calculation only, at once
go run ./21-production-engineering/toillab
```

1. Set `promise` to 90 hours. What happens to the second rule? What have you given up, and what have you gained?
2. Your automating is only half as good: `saves` = 0.025. Which columns fall over now? What does that tell you about "a tenth is enough"?
3. In `rotation`, take a quiet service with one incident every two weeks. How many people are too many now? What follows from that for services that hardly ever fail?

## Exercises

1. **Measure.** Write down for one week everything you do for the second time, with minutes. Sort it by payback. What's in first place, and did you expect it?
2. **Decision.** A script restarts a program that hangs, on average four times per day. It's worked for two years. Write down what speaks for repairing the program, and what for leaving everything as it is. What number decides?
3. **A conversation.** Your manager wants 20% fewer incidents by summer, as a goal for the team. What will happen? Suggest two numbers that belong to it.
4. **Ownership.** You find a service that nobody knows. It has 40 requests per hour. Plan its end in five steps, so that nobody is surprised and each step can be taken back.

## Common misconceptions

- **"We'll automate when it gets calmer."** It won't get calmer. That's the point.
- **"More people solve it."** For a while. The work grows with the users, and the team doesn't.
- **"Fewer releases are safer."** Same number of mistakes, longer search, more that goes back.
- **"Everybody is responsible."** Then nobody is called.

## Interview perspective

At senior level, you're asked how you'd help a team that's drowning. Don't answer with a tool. Say that you'd first measure for two weeks where the time goes, then protect a fixed share for reducing it, and take the short, frequent tasks first. Explain why "when there's time" doesn't work: below a certain amount of free time, the work grows faster than you can reduce it. And if you're asked about metrics, name two that pull against each other, and say how each can be cheated.

## Solution to the prediction

(a) **28 hours per week** if nobody leaves, and **116** if one person is missing for five months. The plan was the same. (b) **The question.** It takes 3.3 hours per week, the report one, and it pays for itself after 5 weeks instead of 24. (c) **The same number**, 21. But 68% of the releases fail instead of 2%, the search takes over two hours each time, and good changes wait three days.

## Summary

Repeated work grows with the users, and the team doesn't. Below a certain amount of free time, you can't reduce it any more, so a fixed share comes first, and it pays for itself in features. Automate what pays back soonest, after asking whether it's needed at all. Take turns with five to eight people, and practice what you rarely see. Small releases don't prevent mistakes, they make them cheap. Watch several numbers that pull against each other. And every service belongs to a team that may also switch it off.

## Further reading

- [Eliminating Toil](https://sre.google/sre-book/eliminating-toil/) — Vivek Rau, *Site Reliability Engineering* (type: book chapter). The definition, and why the limit is half.
- [DORA's software delivery metrics](https://dora.dev/guides/dora-metrics/) (type: guide). Read "Common pitfalls" before you show the numbers to anybody.
- [Ironies of Automation](https://ckrybus.com/static/papers/Bainbridge_1983_Automatica.pdf) — Lisanne Bainbridge, 1983 (type: paper, 5 pages). Forty years old, and it describes your last incident.
- [Working in small batches](https://dora.dev/capabilities/working-in-small-batches/) — DORA (type: guide). How to cut large changes into pieces that can be released.
