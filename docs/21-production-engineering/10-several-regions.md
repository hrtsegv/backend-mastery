---
title: "The backup was “physically isolated”, in the building that burned down"
sidebar_label: Several regions
description: "Two fires, in Strasbourg and in Paris, and the same question: where is it really? An inventory that you can ask what survives the loss of a zone, a region or an account. What the reserve for a region costs, and why a law can change that. A customer who doesn't exist and shows where personal data goes. And a runbook that you can start twice."
---

# The backup was "physically isolated", in the building that burned down

In the night of March 10, 2021, a data center of OVH in Strasbourg burned down. A company that had its servers there had also paid for backups. The contract said that they were "physically isolated" from the server. After the fire, it turned out that they were [in the same building](https://blocksandfiles.com/2023/03/23/ovh-cloud-must-pay-damages-for-lost-backup-data/). Everything was gone.

A court gave the company about €100,000. In 2025, a higher court saw it differently: [physically isolated doesn't mean far away](https://www.lemondeinformatique.fr/actualites/lire-incendie-ovh-la-sauvegarde-physiquement-isolee-en-question-96748.html). It only means separate. €1,800.48 were left.

Two years after Strasbourg, water ran into a battery room in Paris, and there was a fire. Google's region there has three buildings, with their own power, cooling and network. One was switched off. That should have been harmless, and [the whole region failed](https://status.cloud.google.com/incidents/dS9ps52MUnxQfyDGPfkY). The copies of an internal database "were not correctly distributed across the three buildings". The majority was in the wrong one.

:::tip[Predict first]
(a) A queue has three nodes, and two of them must agree. Your region has three zones. What do you have to check so that you survive the loss of one zone? (b) You have four regions around the world, and any one of them may fail. How many servers do you need in total, compared with what the busiest hour of the world needs? And if customers from Europe have to stay in Europe? (c) You search all systems outside of Europe for the e-mail address of a European customer. Which places do you miss?
:::

[Module 17](../17-reliability/09-losing-a-region.md) is about the disaster: who decides, four strategies, how plans decay, and the way back. This chapter is about the years before: what you have to know, buy and practice when a system runs in more than one place.

## Where is it really?

"In three zones" is a sentence about one part of the system. Ask it for each part, and for each thing that this part needs. `regionlab places` does that with the inventory of an invented shop. The team would say: *three zones, and the backup is in another region.*

| What's left if we lose … | any zone | the region | the account |
|---|:-:|:-:|:-:|
| Servers of the shop | works | – | – |
| Database | works | – | – |
| Queue: 3 nodes, 2 must agree | **gone** | – | – |
| Images of the programs | works | – | – |
| Backup, in the other region | gone | **gone** | gone |
| Login of the employees | **gone** | – | – |

- **The queue** has two nodes in the same zone, because the third was full on the day it was built. That's Google's mistake, on a small scale. Nothing shows it until the zone is off.
- **The backup** is in the other region, that's true. But it's encrypted, and *the key* is only in the first one. A backup without its key is noise.
- **The login of the employees** runs in one zone. If that's the one that fails, nobody gets in to repair anything.

Five changes later, a team can start again after losing the region, or even the account: a third node in the third zone, the key in the other region, a second backup in an account to which nobody has daily access, a copy of the images, and a login at another company.

The program has 70 lines, and the most important part isn't the code. It's the list. For each thing: where are the copies, how many have to be left, and what does it need? **Names aren't places.** "Isolated", "redundant" and "zone 2" are names. Ask the provider for the building.

### The page that asks everybody

The fire in Paris had a second effect. Parts of Google's console failed *worldwide*, because some calls collect their answer from all regions, and one didn't answer anymore. The solution at 3:38 in the morning was to take Paris off the list.

You have such a page as well. It's the overview, the search over all customers, the monthly report. Give each region a time limit, and show the rest with the note "Paris is missing".

## What does the reserve for a region cost?

`regionlab load` calculates with users in Europe, on both coasts of America, and in Asia, each with its own evening. 100% are the servers that the busiest hour of the world needs:

| How it's built | Servers |
|---|---:|
| Two regions, each can hold everything | 200% |
| Three regions, two can hold everything | 150% |
| Four regions near their users, no reserve | 134% |
| … one may fail, its users go to the *nearest* one | **206%** |
| … one may fail, its users are spread over *all the others* | **147%** |
| … the same, but Europeans have to stay in Europe | **191%** |

**More regions make the reserve cheaper**, because each one that fails takes a smaller part with it. And when it's evening in Europe, it's early afternoon in New York. The others have free servers.

**But only if the users are spread.** "To the nearest region" sounds sensible, and many global load balancers do it by default. Then a small region has to hold a large neighbor. If it can't, it falls over too, and the next one gets both.

**And then comes the law.** If data from Europe has to stay there, it's no longer one pool, but two. Europe needs its own second region that can hold everything. So the question "which data may go where?" isn't a detail for later. It decides how many regions you need, and it costs a third more servers here.

## A customer who doesn't exist

"Our data on Europeans stays in Europe." How do you know? The database is easy. But a request leaves traces in ten other places, and many of these are "for the whole company", which usually means in one region.

You can measure that. Create a customer who doesn't exist, with a word in the address that occurs nowhere else in the world. Then search for it in all places *in which it mustn't be*. `regionlab marker` does this with real bytes, as Go programs write them:

| Left in the wrong region | The address | The rare word | … and unpacked | … and derived |
|---|:-:|:-:|:-:|:-:|
| Central logs | found | found | found | found |
| Access log of the proxy | | found | found | found |
| Label of a metric | | found | found | found |
| Search index | | found | found | found |
| Error report with the request | | | found | found |
| Traces, compressed | | | found | found |
| Backup, compressed | | | found | found |
| Copy of the e-mail | found | found | found | found |
| Event for the statistics | | | | found |
| Address of the profile picture | | | | found |
| Queue | | | | found |
| **Together** | **2 of 11** | 5 | 8 | **11** |

**Whoever searches for the address finds two of eleven.** The proxy has written `%40` instead of `@`. The metric has lowercase letters. The search index has cut the address into words. The error report contains the request as a `[]byte`, and Go writes this as Base64 into JSON. So take *one word, only lowercase letters and digits*, and unpack what you find.

The last three lines contain no address at all, only values that were made from it: two hashes and the customer number. Is that still personal data? Often yes, because you, or somebody else, can find the person again with it. The [European regulation](https://gdpr-info.eu/recitals/no-26/) speaks of "additional information" with which that's possible. Whether it applies in your case is a question for a lawyer. Your job is to know that these values are there.

Let this customer sign up every night, order something, and have their account deleted. That gives you two tests: *does data leave the region?* And *is it really gone after a deletion?* Expect the second one to fail at first.

## A runbook that you can start twice

The day has come, and you move. It's a day on which the network is disturbed, otherwise you wouldn't be moving. So the commands of your move also fail. `regionlab runbook` plays this 100,000 times. Two of ten commands fail. For one of ten, it's worse: it was carried out, but the answer is lost.

| Six steps | Right | Stuck | "Done", but wrong |
|---|---:|---:|---:|
| A list of commands, stops at an error, three attempts | 23% | **77%** | 0% |
| Each command until it works, up to 10 times | 67% | 23% | 10% |
| … and "already exists" isn't an error | 87% | 0% | **13%** |
| Look, do, look again | **100%** | 0% | 0% |

**The list of commands** gets stuck because it can't be started twice. "Make B's database the original" was carried out, only the answer got lost. On the second attempt, the command says "I'm not a copy", and the script ends. At this point, a person has to understand a half-finished move at night.

**Simply repeating** is worse in one respect. "Start 20 more servers" was carried out twice, and now there are 40. The script says "done".

The last line is a small pattern:

```go
type step struct {
	name string
	done func() bool   // asks the world, not a list with ticks
	do   func() error
}

for _, s := range steps {
	for range 10 {
		if s.done() {
			break
		}
		_ = s.do()     // what counts is what the next look says
	}
	if !s.done() {
		return fmt.Errorf("stuck at %q", s.name)
	}
}
```

You can start this program as often as you like. It can also be stopped in the middle and continued by somebody else. And if you only let it look, without doing anything, it answers the question "how far are we?".

But there's a trap in it. In reality, a new server only appears after a minute. If `done` doesn't see it until then, the step orders the next 20, and again. With this change, the lab's last line falls from 100% to **0.8%** right. So say **the goal, not the change**: "there should be 30", not "20 more". A command like this may arrive ten times.

## The drill

[Module 17](../17-reliability/09-losing-a-region.md#practicing) has the levels, from reading aloud to an unannounced move. In daily work, you need a form, so that a drill isn't an adventure but an appointment:

```text
Drill 2026-Q4          Moved: checkout, west → north. 5% of the users,
                       then all of them, for one hour
Promised               60 min, at most 30 s of lost writes
Measured               41 min, 4 s
Surprises              1. the partner's webhooks still went to west
                       2. nobody in the team had rights for the DNS
Data compared          orders on both sides: 0 of 18,204 differ
Next time              also without the person who wrote the runbook
```

The line "data compared" is easily forgotten. "It runs again" and "the data is right" are two different sentences.

## What breaks this design?

- **What has been restored starts to work.** After the fire in Strasbourg, engineers got the backup server of another customer running again. It had scripts that delete old data. They [started with the server](https://blocksandfiles.com/2023/03/23/ovh-cloud-must-pay-damages-for-lost-backup-data/), and the backup was gone as well. A system from yesterday sends yesterday's invoices, reminders and deletions. *Start it with all jobs switched off.*
- **The two regions aren't the same anymore.** One got a permission by hand, in a night in March. Both have to come from the same files, and each allowed difference is written down in one list. Everything else is an alarm.
- **Releases go everywhere at once.** Then you have two regions and one failure domain. One region after the other, with a pause ([Chapter 2](./02-deployment-strategies.md)).
- **The second region is only paid for.** Without real users, nobody knows whether it works. A few percent, all the time, are the best test that exists.
- **The law changes, or the customer does.** Write down for each kind of data where it may be, and why. Then the next question takes an hour and not a quarter.

## Experiment

```bash
cd projects/labs
# at once, no server needed
go run ./21-production-engineering/regionlab
```

1. Replace the inventory in `places.go` with a system of yours. Fill in the places *without looking them up* first, and then check them. How many were wrong?
2. Take `märk-er+7` as the marker's rare word. How many places does each search find now? What does this say about choosing a marker?
3. Let the new servers in `runbook.go` appear only after three more looks. Then repair it with a command that names the goal.

## Exercises

1. **Majorities.** Five nodes, two of which must be allowed to fail. You have (a) two zones, (b) three zones. Distribute them so that you survive the loss of one zone, or show that it's impossible.
2. **Calculation.** Three regions in one time zone, 60% busy each at the peak. One fails, and its users are divided equally. How busy are the other two? And if all go to the nearest one? From which load on is this dangerous?
3. **Design.** A customer has the right to have their data deleted within 30 days, and you keep backups for 90. Name two ways out. What does each of them cost, and what do you do when you have to restore a backup?
4. **Review.** Someone shows you a move as a shell script with 14 lines and `set -e`. For each kind of command, say what happens the second time. What do you change first?

## Common misconceptions

- **"We're in three zones."** Every part? With its majority, its key, and the login of the people who repair it?
- **"With two regions, we're safe."** Against a fire. Not against a release that goes to both, or against a deletion that's copied.
- **"No personal data in the logs, that's our rule."** Search for the customer who doesn't exist.
- **"The runbook is good, we've read it."** Start it twice.

## Interview perspective

"How would you make this multi-region?" Don't start with replication. Ask what it should protect against, which data may leave the country, and how much one hour of outage costs. Then talk about the capacity: with two regions, you pay for everything twice, and with four, for half of it on top, if the users can be spread. If you then say that a majority in one building makes three zones worthless, and that you'd test the move every month with real users, you sound like somebody who has done it.

## Solution to the prediction

(a) That the **three nodes are in three different zones**, today and after each repair, and that everything the queue needs is, too. (b) **147%** if the users of the failed region are spread over all others, and **191%** if Europeans have to stay. With "to the nearest one", it's 206%. (c) **Nine of eleven**, if you search for the address as it is.

## Summary

Ask for every part where it really is, how many copies have to be left, and what it needs. A majority in one building and a key in the wrong region make a redundant system fail completely. Several regions make the reserve cheaper if users can go anywhere, and laws can forbid that. A customer who doesn't exist shows where data goes, and whether deleting works. A move happens on a bad day, so its steps look first, name the goal, and can be started twice. And after each drill, compare the data.

## Further reading

- [Incident report for europe-west9](https://status.cloud.google.com/incidents/dS9ps52MUnxQfyDGPfkY) — Google Cloud (type: incident report). Read the parts "Regional Impact" and "Global Service Impact".
- [Static stability using Availability Zones](https://aws.amazon.com/builders-library/static-stability-using-availability-zones/) — Amazon Builders' Library (type: article). How to build so that nothing has to be created on the day of the loss.
- [GDPR, recital 26](https://gdpr-info.eu/recitals/no-26/) (type: law). When data is still personal, in a few sentences.
- [Disaster recovery planning guide](https://docs.cloud.google.com/architecture/dr-scenarios-planning-guide) — Google Cloud (type: documentation). A good list of questions, and it applies to other providers as well.
