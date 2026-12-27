---
title: "The alarm took one minute, and the correction took 38"
sidebar_label: "Case study: notifications"
description: "A message to people can't be taken back, and each one makes the next one less welcome. A login code that waits behind a campaign for ten million phones, a first step of 10,000 people that shows nothing, 15 messages per day that become five, and a system whose main work is not to send."
---

# The alarm took one minute, and the correction took 38

On January 13, 2018, a warning officer in Hawaii believed that a drill was real. In a menu, they chose the ready-made text "BALLISTIC MISSILE THREAT INBOUND TO HAWAII. SEEK IMMEDIATE SHELTER. THIS IS NOT A DRILL", and confirmed the question whether they were sure. That was at 8:07. At 8:08, their own phone showed the message, like all the others in the state.

At 8:10, those in charge knew that there was no missile. The correction came at 8:45. In between, [the report](https://docs.fcc.gov/public/attachments/DOC-350119A1.pdf) shows people who work: they stop the repeats of the message (8:12), discuss which kind of message a correction is (8:27), call somebody who doesn't answer (8:30), and write a text (8:31 to 8:44). For the alarm, there was a template. For the correction, there was none.

Nothing was broken. Everything that was sent was delivered. It was a perfect notification system, and nobody had designed the moment after the mistake.

:::note[Attempt first]
Take 45 minutes and an empty [design sheet](./01-the-design-method.md#the-design-sheet). An app for runners has 20 million users, and 40 teams want to tell them something: login codes, "Ben has commented on your run", "tomorrow's race is cancelled because of a storm", and a campaign for new shoes to 10 million phones. Together, that's 60 million messages per day by push, mail and SMS. Nobody should be woken up at night, people can choose what they get, and one day somebody will send something wrong. Design the system.

Predict as well: (a) The campaign leaves at 10,000 messages per second, and a login code gets into the same queue. How long does the person wait? (b) The text of the campaign has a wrong price. You send it to 10,000 people first, wait for half an hour, and then to all the others. How many get the wrong price?
:::

## The hard part

*A message can't be taken back, and each one makes people a little less willing to read the next.*

Sending is the easy half, and others do it for you: Apple, Google, a mail provider. The design is about the other half. When do you *not* send?

## One queue, and 35,200 useless codes

`belllab` puts the campaign and the login codes into one queue. 10,000 per second is the [usual limit](https://firebase.google.com/docs/cloud-messaging/throttling-and-quotas) of Firebase for one project:

| | Longest wait | Later than a minute | Expired on arrival |
|---|---:|---:|---:|
| One queue for everything | 17 min | 47,250 of 50,250 codes | **35,200** |
| Codes have a lane of their own | under 1 s | 0 | 0 |

So messages need classes. Teams would like to choose a priority from 1 to 10, and after a year, everything would be a 10. Ask them something else, as the [message log](./10-message-log.md) did: **until when is this message of any use?**

| Kind | Useful for | If we don't know whether it arrived | At night? |
|---|---|---|---|
| Login code | 5 minutes | send a *new* code, on another way too | yes |
| Warning: the race is cancelled | until the start | send it again. Twice is better than never | yes |
| News: a comment | a day | leave it | no |
| Campaign | a day | leave it. Never twice | no |

The first column gives every message an end. Without one, it doesn't disappear: Firebase keeps a message for a phone that's switched off [for four weeks](https://firebase.google.com/docs/cloud-messaging/customize-messages/setting-message-lifespan) if you don't say anything else **[Guaranteed]**. Somebody comes back from their holiday, switches on their phone, and learns that the race of three weeks ago is cancelled.

The second column answers a question that sounds like theory. "At least once or at most once?" isn't a property of the system here. It's a property of the *message*.

## A campaign is a deployment

It goes to everybody, it can contain a mistake, and it can't be rolled back. So it needs what a deployment has: a small first step, a pause, and somebody who looks. How small?

In the lab, 6% of the people open the message, and one in 500 of those writes to us because of the wrong price. After three such letters, somebody needs five minutes to stop the rest. 2,000 campaigns:

| Plan | A good campaign needs | Wrong messages, median |
|---|---:|---:|
| Everything at once | 17 min | 4.8 million |
| First 1,000, then 30 minutes of waiting | 47 min | 4.8 million |
| First 10,000, then 30 minutes | 47 min | **4.7 million** |
| First 100,000, then 30 minutes | 47 min | **100,000** |

The step with 10,000 people is theater. It looks careful, it costs half an hour, and it changes nothing. 10,000 people are 600 who read it, and 1.2 who write. Silence after a small step doesn't mean "all is well". It means that nobody could have told you.

> The first step has to be so large that a mistake would reach you: *letters you need* / (share that opens × share that writes). Here, 3 / (0.06 × 0.002) = 25,000 people, and four times that to be nearly sure.

A colleague who reads the text aloud before it's sent is cheaper than all of this. Hawaii now has [both](https://docs.fcc.gov/public/attachments/DOC-350119A1.pdf): two people for each alarm, and a template for the correction. Copy that. **Before a campaign leaves, its correction is written,** and whoever may send may also correct.

### Your own campaign as an attack

600,000 people open the app within minutes, and each of them sends twelve requests. If your service has 4,000 requests per second to spare:

| Messages per second | Sent after | Most requests on top | Too much for |
|---:|---:|---:|---:|
| 100,000 | 1 min | 15,600/s | 9 min |
| 10,000 | 16 min | 6,100/s | 13 min |
| **5,556** | 30 min | 3,700/s | 0 min |

The third line comes from a formula: spare requests / (share that opens × requests for each). So the speed of a campaign isn't decided by the provider. It's decided by what *you* can bear. Google adds a second reason to be slow: its service gets [more than twice the traffic](https://firebase.google.com/docs/cloud-messaging/scale-fcm) in the first moments of each hour, and asks you to keep away from :00, :15, :30 and :45.

## Fifteen messages become five

Now the small news. Somebody comments, somebody answers, and ten minutes later there are 14 comments. `belllab` lets 20,000 people live with this for a week. Each has three conversations per day and looks into the app six times:

| Rule | Messages per day | Worst 1% of days | One knows after |
|---|---:|---:|---:|
| One for each comment | **15.4** | 69 | 0 min |
| … unless it has been seen in the app | 12.5 | 54 | 0 min |
| … and wait for two minutes first | 8.5 | 34 | 2 min |
| **The first at once, then a rest of 10 min, 1 h, 4 h** | **5.2** | 13 | 7 min |
| … and the first one waits for two minutes, too | 4.9 | 12 | 5 min |
| Every hour | 3.0 | 7 | 22 min |
| Once a day at 8:00 | 0.4 | 2 | 101 min |

*(Median time. How people behave is our assumption.)*

The fourth rule is the interesting one. The first comment is told at once. After that, the pauses grow, *as long as the person doesn't look*. The next message then says "Ben and 13 others". Whoever opens the app has shown interest, and starts again from the beginning. A third of the messages, and nobody has to choose anything in the settings.

The line below it is even a little better in every column: a first message that waits for two minutes already contains the second comment. For comments, take it. For "your driver is at the door", don't. So the delay belongs to the *kind* of message as well.

The second line saves a fifth with one question: has the person seen it already? That's why the system that decides has to know what happens in the app, and can't be a simple pipe.

## The architecture

```mermaid
flowchart LR
  T["40 teams say<br/>what happened"] --> D["Decide: to whom,<br/>when, or not at all"]
  D --> L["One lane<br/>for each kind"]
  L --> P["Push, mail,<br/>SMS"]
  P -->|"bounced, opened,<br/>switched off"| D
```

**Teams say what happened, and not what to send.** "Ben has commented on run 99", for person 4,711, of the kind *comment*. They don't choose the channel, the time or the wording. Each kind is a row in a table with an owner: how long it's useful, which channels in which order, how it's collected, how many per week, and whether it may wake somebody up.

**One place decides, and writes down why:**

```text
person  kind     event            decision                         when
4,711   comment  run 99, Ben      sent, push                       18:02
4,711   comment  run 99, Lea      collected until 18:12            18:03
4,711   comment  run 99, Tom      not needed, seen in the app      18:04
4,711   shoes    campaign 88      not sent, 2 this week already    18:30
```

This table is worth more than any dashboard. "Why didn't I get it?" and "why did I get this?" are the two questions that the support team hears. Here's the answer to both.

**The lanes have their own limits, their own keys and their own sender address.** The last one is easy to miss. If enough people mark your campaign as spam, mail providers trust *your address* less. Google wants fewer than [0.3% of complaints](https://support.google.com/mail/answer/81126), and suggests different addresses for different kinds of mail. Otherwise, the shoes of the marketing team put the login codes into the spam folder.

**The channel is a decision about money.** Ten million messages cost nothing as push, about $1,600 as [mail](https://aws.amazon.com/ses/pricing/), and at least $83,000 as [SMS](https://www.twilio.com/en-us/sms/pricing/us) (list prices, December 2026).

| Rejected | Because | What would change our mind |
|---|---|---|
| Each team calls the provider itself | nobody knows what one person gets from all of them together | one team |
| One queue with priorities | everything becomes a 10 | a few thousand messages per day |
| Send everything, people can switch it off | they switch off *everything*, and with it the storm warning | – |
| "Exactly once" | the provider's answer can get lost like any other ([Module 11](../11-distributed-foundations/05-delivery-semantics.md)) | – |

**Promises.** A login code is with the provider within a second, in 99.9% of the cases. Between 22:00 and 8:00 where the person is, only codes and warnings leave. Nobody gets more than two campaigns per week. For 90 days, every decision can be explained.

**Five failures.**

1. *The provider doesn't answer.* Look at the table of kinds. A code is replaced by a new one, by SMS after 30 seconds. A campaign isn't repeated.
2. *The place that decides is gone.* Codes and warnings go on without it, with a short built-in rule. Everything else waits, and expires if it takes too long.
3. *The text is wrong.* Each lane asks before every thousandth message whether this campaign is still allowed. The stop works within a second, and the correction is ready.
4. *A program goes in circles* and creates 1,000 news about one event. The last step before the provider knows a hard limit for each person and hour, whatever the others have decided.
5. *We don't know where somebody is.* "8:00" is a question about a time zone, and people travel. Take the one that the app reported last. If there's none, send at a time that's daytime in all countries in question, or don't send.

**Attackers.** Somebody enters thousands of expensive foreign numbers and asks for login codes, because they [earn a share](https://www.twilio.com/docs/verify/preventing-toll-fraud) of each SMS. So there's a limit per country and prefix, and an alarm if few of the sent codes are *used*. Others will imitate your messages. That's why yours never contain a link to the login. And a phone lies on a table: what's on the lock screen is read by everybody.

**What we watch.** For each kind: the time until it's sent, the share that's opened, and **the share of people who switch this kind off within a day.** That's the price of a message. Show it to the team that sends it.

## Ten times, a hundred times

At **10×**, there are 600 million messages per day, 7,000 per second on average. The senders are simple programs and grow without a problem. What's full first is the contract with the provider: 10,000 per second per project. Ask in time. Google wants [15 days](https://firebase.google.com/docs/cloud-messaging/throttling-and-quotas) for a planned event.

At **100×**, the place that decides is the system. For each person, it has to know what's unseen, when the last message was, and how long the rest is. That's perhaps 100 bytes for each of two billion people, 200 GB, divided by person. All events of one person go to the same machine, so nobody has to lock anything.

At **a hundredth**, it's one table with a column `not_before`, a worker, and one mail provider. But write down the kinds, the end of each message and the reason for each decision even then. These three cost nothing now, and can't be added later.

## What breaks this design?

- **Everybody becomes urgent.** A team finds out that *warning* also works at night. So only one person may change the kind of a message, and the number of warnings per month is public.
- **"Opened" becomes a goal.** Then the best message is one that frightens people. Measure how many stay, and not how many tap.
- **The end isn't checked at the end.** A message waits for two hours in front of the provider, and the program that takes it out doesn't look at the clock. Check right before sending, and give the end to the provider as well.
- **People have three phones and a browser.** The comment was read on one, and the other two still show it. "Seen" has to reach the other devices too.

## Experiment

```bash
cd projects/labs
go run ./20-system-design/belllab     # 7 s
```

1. How large does the first step have to be if only one in 5,000 writes to you (`writes`)? Calculate it with the formula, and then put your number into the list of plans.
2. Your app is a success: people look into it 20 times per day instead of 6 (the loop with `range 6`). Predict what happens to the lines "unless it has been seen" and "once a day".
3. Invent a rule of your own as a `policy`. Can you get below four messages per day while people still know within 15 minutes?

## Exercises

1. **Calculation.** Your service can bear 9,000 extra requests per second. 4% open the message, and the app sends 20 requests. How fast may a campaign to 5 million phones be, and how long does it take? What's cheaper: more servers, or an app that sends five requests?
2. **Decision.** Which kind, which end, which channel: (a) "your password was changed", (b) "your friend is running right now", (c) the monthly summary, (d) "we've had a data leak"?
3. **Debugging.** Since Monday, 9% fewer people log in. No errors. The time until a code is sent is normal, 0.4 seconds. What do you look at, and which two explanations would you check first?
4. **Design.** Write the runbook for a wrong campaign: who may stop it, how do they know that it has stopped, who gets the correction, and what does it say? Then measure how long it takes in a test. Hawaii needed 38 minutes.

## Common misconceptions

- **"Notifications are a queue with workers."** That's how they're sent. The design is the decision before it.
- **"We'll start with a small group, so nothing can happen."** Only if the group is large enough to tell you.
- **"A stop button takes it back."** It stops the rest. What's on the phones stays there, and needs a second message.
- **"The user can configure it."** Almost nobody will. The default *is* the product.

## Interview perspective

"Design a notification service" usually ends in a drawing with a queue, workers for push, mail and SMS, and retries. Begin with "until when is this message of any use?", and derive the lanes, the ends and the retries for each kind from it. Then name the hard part: it can't be taken back. That leads to steps for campaigns, and you can calculate how large the first one has to be. If you're asked about exactly once, answer for each kind separately. A strong last sentence: "I'd measure how many people switch it off after each kind."

## Solution to the prediction

(a) **Up to 17 minutes**, and more than eight on average. The code is valid for five. (b) **4.7 million**, nearly as many as without the first step. Among 10,000 people, only one would have told you.

## Summary

- A message can't be taken back. Prepare the correction before you send.
- Ask until when a message is useful. Its lane, its end and its retries follow from that.
- The first step of a campaign has to be large enough for a mistake to be noticed. The speed follows from what your own service can bear.
- The first news at once, then growing pauses while nobody looks: a third of the messages.
- Write down each decision with its reason, also the decision not to send.

## Further reading

- Federal Communications Commission, [*Hawaii Emergency Management Agency, January 13, 2018 False Alert*](https://docs.fcc.gov/public/attachments/DOC-350119A1.pdf) (type: investigation report). Read the timeline from page 11 on. Which of the 38 minutes could a program have saved?
- Google, [*Best practices when sending FCM messages at scale*](https://firebase.google.com/docs/cloud-messaging/scale-fcm) (type: documentation). Traffic peaks from the view of the one who receives them.
- Google, [*Email sender guidelines*](https://support.google.com/mail/answer/81126) (type: guideline). What a mail provider wants from you, and why your campaigns and your login codes shouldn't share an address.
