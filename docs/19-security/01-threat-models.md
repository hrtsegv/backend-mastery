---
title: "120 questions answered, and the invoices were public anyway"
sidebar_label: Threat models
description: "A threat model asks who could reach what, by which steps, and which control takes a step away. A small attack graph with 35 steps and 19 controls, calculated: the five controls from the questionnaire remove none of 18 ways, and the best seven remove all of them only together."
---

# 120 questions answered, and the invoices were public anyway

*This story is constructed. The numbers are calculated below.*

A company sells invoicing software. A large customer sends a security questionnaire with 120 questions, and the team works on it for a month. In the end there's a web application firewall, every disk is encrypted, TLS runs on the inside too, passwords change every 90 days, and administrators have a second factor. Every answer is "yes".

Six weeks later, a customer changes the number at the end of a link from `/invoices/48213` to `/invoices/48214` and reads somebody else's invoice. Then they write a loop. None of the five controls was in the way.

:::tip[Predict first]
The model below has five kinds of attackers and four things worth protecting, which makes 18 possible ways. (a) How many of the 18 do the five controls from the questionnaire take away? (b) You may choose the best *three* of 19 controls. How many ways are left? (c) You take the seven controls that help most when each is looked at alone. Are those the best seven?
:::

## Four questions

A list of vulnerabilities doesn't tell you what to do on Monday. A threat model does. It answers four questions, which come from the [Threat Modeling Manifesto](https://www.threatmodelingmanifesto.org/):

1. **What are we working on?** A drawing with the parts, the data, and the *trust boundaries*: lines at which data or requests come from somebody you trust less.
2. **What can go wrong?** Who wants what, and by which steps would they get it?
3. **What are we going to do about it?** For each step: remove it, make it harder, notice it, or live with it. In writing.
4. **Did we do a good job?** Which step is missing? What was wrong the last time?

STRIDE (spoofing, tampering, repudiation, information disclosure, denial of service, elevation of privilege) helps with question 2. Go along every arrow in the drawing and ask all six. It's a tool for thinking of things, not a form to be filled in.

## Assets, starts and steps

Our invoicing service has web servers, a worker that turns uploads into PDFs and calls webhooks, an admin API for support, a database, backups, and a pipeline that deploys all of it. The model needs three lists.

**What's worth protecting?** Name things whose loss you'd have to explain to somebody: all invoices, money that's paid to another account, the backups, the key that signs logins. "The server" isn't an asset. It's a step.

**Where does somebody start?** Not "a hacker", but a position with abilities:

| Start | What they already have |
|---|---|
| Anybody | a browser, lists of leaked passwords |
| A customer | a normal account, which costs nothing |
| A stolen laptop | an engineer's VPN and cloud login |
| A bad library | runs in your pipeline and in production |
| A support agent | the admin tool, for good reasons |

The last three are the ones that teams forget. They're also the ones for which a firewall is behind the attacker.

**Which steps are there?** Each step leads from one position to the next, and costs time: *a customer → enter an internal address as webhook → requests from inside → ask the metadata service → the worker's cloud rights → read the bucket with the exports → all invoices.* Our model has 35 steps. The days are estimates by hand **[Approximation]**. What counts is the order of magnitude, and which ways exist at all.

## Before any protection

`threatlab` looks for the cheapest way from each start to each goal, in days of work:

| Start | All invoices | Money | Backups gone | Signing key |
|---|---:|---:|---:|---:|
| Anybody | 1.1 | 2.5 | 2.1 | 2.1 |
| A customer | 1.0 | 2.5 | 2.0 | 2.0 |
| Stolen laptop | 1.0 | 1.5 | 0.7 | 0.7 |
| Bad library | 1.1 | 1.1 | 0.8 | 0.8 |
| Support agent | 5.0 | 0.1 | · | · |

Look at the first two rows. "Anybody" is only 0.1 days behind "a customer", because signing up takes a few minutes. If your service is open to the public, **the boundary between outside and logged in is worth 0.1 days**. Anything that only protects against people without an account protects against nobody.

## What does one control change?

A control is worth something if it takes a step away from somebody. So let's switch on one at a time and count how many of the 18 ways disappear:

| One control alone | Ways gone | Take longer |
|---|---:|---:|
| Changes of account numbers are confirmed and wait | 5 | 0 |
| Small rights for each service | 4 | 0 |
| Backups in another account | 4 | 0 |
| Signing key in a KMS | 4 | 0 |
| Admin rights only for an hour, on request | 2 | 1 |
| Pipeline without lasting secrets | 2 | 0 |
| Outgoing requests through a filter | 1 | 4 |
| Services prove who they are | 1 | 1 |
| Admin API has limits | 1 | 0 |
| Metadata service needs a token | 0 | 4 |
| **Owner check in every query** | **0** | **2** |
| Second factor · no trust in the network | 0 | 1 |
| Sandbox for the PDF tool · second person for every change | 0 | 0 |
| Encrypted disks · TLS inside · new passwords · WAF | 0 | 0 |

Two rows deserve attention.

**The owner check removes nothing on its own.** It's the hole from the story, and it has to be closed at once. But it's *one* way of several. Without it, a customer takes the next one, through the webhook, and needs 2.5 days rather than one. That's the normal case, not an argument against the check: closing the cheapest way makes the second cheapest the cheapest.

**The last row does stop somebody.** Encrypted disks stop a thief in the data center. TLS inside stops a listener on the network. These people are in the model, and the controls work against them. They just aren't among the five who start in our table. **Theater isn't a control that does nothing. It's a control against somebody you don't have, while those you do have walk past.**

### And in combination?

The lab tries every set of controls (50,388 sets of seven) and counts the ways that are left:

| Controls | The best set | The best single ones together |
|---:|---:|---:|
| 1 | 13 | 13 |
| 2 | 9 | 9 |
| 3 | 5 | 7 |
| 4 | 4 | 5 |
| 5 | 4 | 5 |
| 6 | 2 | 5 |
| 7 | **0** | **4** |

The best seven are: the owner check, the filter for outgoing requests, a sandbox for the PDF tool, admin rights for an hour, a pipeline without lasting secrets, confirmed changes of account numbers, limits in the admin API. **Four of these remove no way at all in the table above**, or only a single one. They close the *last* open way, and nobody sees their value as long as others are open.

Two things follow for your planning:

- **Rank ways, not controls.** "Which control is best?" has no answer. "How does a customer reach all invoices, and what's the cheapest set that cuts all of those ways?" has one.
- **The first few do most.** Three controls remove 13 of 18 ways. If you have a month, take the three, and write down what stays open.

All 19 together leave zero ways. Don't believe this number. **A model without open ways is a model with missing steps.** Nobody in it blackmails an administrator, and nobody finds a new hole in the VPN. Its use lies in the comparison, not in the zero.

## Written down in a page

A threat model that nobody reads doesn't exist. One page per service is enough. Here's the one for the feature flag service from [P2.1](../06-go-production/15-project-config-service.md), shortened:

```text
flagsvc: threat model                    owner, date, next look

What    Admins change flags over HTTP. Services read them all the
        time. A change is live everywhere within seconds.
Worth   1. Who can switch a flag can switch off "check payment".
        2. Rules contain customer ids and mail addresses.
        3. If it's down, services keep the last state.
From    a service in the cluster · an admin's laptop · a bad library
        (from outside: not reachable)

Way                                       What we do
a service sets a flag instead of          own role for writing,
  reading                                 checked per flag [done]
stolen admin token                        lives 1 h, second person
                                          for flags "critical" [June]
library reads all rules, sends mail       rules only contain hashes
  addresses out                           of addresses [done]
somebody floods the stream endpoint       limit per service [done]
an admin sets a wrong flag on purpose     history that they can't
                                          change; we accept the rest

Accepted  Whoever may deploy flagsvc can do everything. That's four
          people. Decided by (name), on (date).
```

The most important part is the last one. **An accepted risk with a name and a date is a decision. Without them, it's an accident that hasn't happened yet.**

When do you look at it again? When an arrow is added to the drawing: a new kind of caller, a new place for data, a new library that runs with rights, a new address from outside. Not every year in March.

## What breaks this design?

- **The numbers look exact.** "2.5 days" is a guess. If a decision changes when you double a guess, then you need a better guess, or the other decision.
- **The step that nobody has written down.** The list can't miss what isn't in it. Two remedies: people from other teams (support knows things), and last year's incidents, your own and those of others.
- **Protection in the drawing, not in the program.** "Services prove who they are" is a box in a diagram until somebody has tried to call without a certificate. Every control in the model needs a test ([Chapter 4](./04-service-identity.md)).
- **The model is as old as the first version.** The dangerous arrow is the one that was added on a Thursday.

## Experiment

```bash
cd projects/labs
go run ./19-security/threatlab     # one second
```

1. Add a start: a partner company with an API key that may read the invoices of *its own* customers. Which two steps do you have to add at least? Which control becomes more important?
2. "Read all secrets" costs half a day. Set it to 10 days. Which set of three is the best now? What does this say about the precision that you need?
3. Your company can afford *one* of the controls this quarter. Which one, if an incident costs: invoices 1 M, money 0.2 M, backups 3 M, signing key 2 M? Add the losses to the lab, and assume that each open way is used once in ten years.

## Exercises

1. **Your own service.** Write the page for a service that you work on. An hour, not more. Name three starts and two assets, and find the cheapest way for each pair. Then show it to somebody from support.
2. **Theater.** Take three controls that exist in your company. For each: from *whom* does it take *which* step? If you can't finish the sentence, ask the person who introduced it. (There's sometimes a good answer.)
3. **Decision.** A team wants to require a second person for every change to the code. In the table, this has the value 0. Why? For which start does it matter, and what else has to be closed so that it does?
4. **STRIDE.** Take one arrow: "the worker calls the customer's webhook". Find one threat for each of the six letters.

## Common misconceptions

- **"We need a security expert for this."** You need somebody who knows the system. That's you. An expert finds more, but starting is worth more than waiting.
- **"We're too small to be attacked."** Leaked passwords and scripts that count up numbers don't ask for the size.
- **"More controls are more secure."** Each one costs attention, and exceptions. Five controls that cut no way have cost the team in the story a month.
- **"It's behind the VPN."** Then a stolen laptop is inside. So is every library.

## Interview perspective

"What could go wrong with this design?" is a question about security even if nobody says so. Weak answers list attacks: injection, XSS, DDoS. Strong answers go in the order of this chapter: "The most valuable thing here is X. A customer, an employee's laptop and our pipeline can reach it. The cheapest way is Y, so I'd do Z first, and I'd accept W for now." The last part is what experienced people listen for.

## Solution to the prediction

(a) **None.** 18 of 18 ways are left, and the cheapest still takes 0.1 days. (b) 5 of 18. (c) No. The seven best single ones leave 4 ways, and the best set of seven leaves none.

## Summary

A threat model names what's worth protecting, who starts where, and by which steps they'd get there. A control is worth what it takes away from one of these people, and often only together with others: the ways that are still open decide. Rank ways instead of controls, cut the cheapest ones first, and write down in one page what you do and what you accept, with a name. Then look at it again whenever an arrow is added.

## Further reading

- [Threat Modeling Manifesto](https://www.threatmodelingmanifesto.org/) (type: principles). One page: the four questions, and the usual ways to do it badly.
- [OWASP Threat Modeling Cheat Sheet](https://cheatsheetseries.owasp.org/cheatsheets/Threat_Modeling_Cheat_Sheet.html) (type: guide). Data flow diagrams and STRIDE with examples.
- [BeyondCorp: A New Approach to Enterprise Security](https://research.google/pubs/beyondcorp-a-new-approach-to-enterprise-security/) — Rory Ward, Betsy Beyer (type: paper). What follows if you no longer trust your own network.
