---
title: "Checkpoint: ten ways to empty a small bank"
sidebar_label: Checkpoint
description: "Attempt-first review of Module 19: judge eight statements, find the two serious flaws in a design, review 90 lines of a bank with ten ways in, reconstruct from a log what somebody did with a stolen key, calculate four limits, and decide about a promise to customers."
---

# Checkpoint: ten ways to empty a small bank

Set aside 170 minutes, or two evenings. Part A is about single statements, Part B is a design with two serious flaws, Part C is a code review, Part D a log of a stolen key, Part E calculations, and Part F a decision. Write down your answers before you open a solution.

:::warning[Attempt first]
In Part C, write down for each find *the request* with which you'd use it, and not only a suspicion. In Part D, note for each statement the line that proves it. "Improve the validation" isn't an answer.
:::

The program in Part C exists: `reviewlab` carries out all ten attacks, against it and against a repaired version. Parts B, D, E and F are constructed.

## Part A: eight statements (25 minutes)

For each: right or wrong, and what's the *one* sentence that explains it?

1. "Our API only accepts tokens with a valid Ed25519 signature from our login service. So nobody gets in with a token that was made for something else."
2. "All services speak mTLS. If a key is stolen, we revoke its certificate, and the thief is out."
3. "If the login service is down, customers who are logged in with tokens of 10 minutes can go on working for up to 10 minutes."
4. "The app on the phone uses PKCE. So the login service knows that it's really our app."
5. "Row-level security also protects us if somebody finds an SQL injection."
6. "I'm looking at a pull request from a stranger. `go build` is harmless, and `go test` isn't."
7. "The audit log is a hash chain with a secret key. If somebody deletes entries, we notice."
8. "Webhooks go to public addresses only. We look up the name and check the address, before each request and before each redirect."

<details>
<summary>Solution to Part A</summary>

1. **Wrong.** The newsletter's tokens and those of confirmation mails have the same signature. `aud`, `iss` and `typ` say what a token was made for ([Chapter 2](./02-sessions-and-tokens.md#twelve-tokens-four-checks)).
2. **Wrong, twice.** Hardly any client looks at revocation lists, and an open connection isn't checked again. Short lifetimes and a maximum age for connections help ([Chapter 4](./04-service-identity.md#certificates-that-expire-while-the-program-runs)).
3. **Right**, on average for 5 minutes. That's what you've bought with tokens. The price is on the other side: somebody who was blocked can also go on for that long.
4. **Wrong.** PKCE proves that whoever exchanges the code is the one who started. *Who* that is remains open. An app on a phone can't keep a secret ([Chapter 3](./03-oauth.md#nine-attacks-one-defense-at-a-time)).
5. **Wrong.** Whoever can write their own SQL also writes `set_config('app.customer', '8', …)`. It helps against forgotten conditions, not against foreign SQL. (Against that, only parameters help.)
6. **Right**, with the toolchain as it's meant to be: building runs no foreign code. The test runs `init` and everything in it, with your rights ([Chapter 12](./12-supply-chain.md#whose-code-runs-and-when)).
7. **Half right.** In the middle, yes. At the *end*, no: a shorter chain is valid. And whoever controls the program has the key ([Chapter 13](./13-when-it-happens.md#who-can-change-the-log)).
8. **Wrong.** Between the look and the connection, the name can change its address. Check at the moment of connecting ([Chapter 9](./09-ssrf.md#two-looks-at-a-name)).

</details>

## Part B: two serious flaws (35 minutes)

A company offers contracts online. Here's the design, as it's on the wiki:

> **`web`** is the only service that's reachable from outside. It checks the login and passes on `X-Customer: <id>` to the services behind it. They're in a private network, use mTLS with certificates for 24 hours, and each only accepts the services on its list.
>
> **`docs`** keeps contracts in a bucket, one folder per customer. `GET /docs/{id}` checks the owner, and gives out a signed link that's valid for 10 minutes.
>
> **`import`** takes a contract from an address that the customer enters ("import from your cloud storage"). It may write into the bucket. So that customers with a slow server don't have to wait, that's done by a worker. If something goes wrong, the customer sees the first 500 characters of the answer, because support asked for it.
>
> **`search`** has its own index, with title and an extract of each contract. `web` calls `GET /search?q=…&customer=…`. The parameters come from the browser. `search` checks that the caller is `web`.
>
> **Backups** of the bucket go to a second region every night, in the same account. All disks are encrypted. Employees have a second factor. There's a pentest once a year.

1. Two flaws let a normal customer read foreign contracts. Find them. For each: the way in single steps, the smallest repair, and the test that would have found it.
2. Which three controls in the text help against *neither* of the two? Whom do they stop?
3. Name two more weaknesses that are less urgent, and say why they're less urgent.
4. You can do *one* thing this week, before the repairs are finished. What?

<details>
<summary>Hint for task 1</summary>

Go along the arrows and ask at each one: whose rights is this done with, and who has chosen the target?

</details>

<details>
<summary>Solution to Part B</summary>

**1a. SSRF in `import`.** Customer enters `http://169.254.169.254/…/iam/security-credentials/import` → the worker fetches it → that's not a contract, so it's an error → the customer sees the first 500 characters: the credentials of the worker's role → with these, they go to the bucket. The design says "may write". In many configurations that includes reading, and overwriting is bad enough.

- *Smallest repair:* a client that checks the address when connecting ([Chapter 9](./09-ssrf.md#check-at-the-moment-of-connecting)), one message for all errors, and version 2 of the metadata service only.
- *Test:* the 15 addresses from Chapter 9, against `import`, with a server inside that must never be asked.

**1b. A missing owner check in `search`.** Customer 7 is logged in and changes `customer=7` to `customer=8` in the address bar. `web` passes the parameter on, and `search` checks whether the *caller* is `web`, which is true. That's a confused deputy: `web`'s right is used for customer 7's wish ([Chapter 5](./05-authorization.md#the-confused-deputy)). The extracts contain foreign contracts.

- *Smallest repair:* `web` takes the customer from the login, never from the URL. Better: `search` takes the number from a signed statement about the customer, and has no parameter for it.
- *Test:* replay a recording as another customer, with one number swapped.

The two flaws have one thing in common: every *single* service does what it should. mTLS works, the lists are right. The mistake is in the question of on whose behalf.

**2.** Encrypted disks (stop a thief in the data center), the second factor for employees (stops somebody with a stolen password), mTLS with lists (stops somebody who's already in the network, but calls directly). All three are reasonable, and neither of the two ways goes past them. The yearly pentest might have found both, up to a year later.

**3.** For example:

- **Backups in the same account.** Whoever gets admin rights deletes both. Less urgent because the way there is longer. But it's quick to change.
- **`X-Customer` as plain text.** Every service on the list can claim to be any customer. Today, only `web` is on it. It becomes urgent with the second one.
- Signed links are valid for 10 minutes for whoever has them. Acceptable, if it's been decided.

**4.** Switch off "import from address". It's one feature, few customers use it, and it's the way to *everything*. For `search`, the repair is one line, so do it at once. If you'd rather switch off showing the 500 characters: that makes the attack blind, but it doesn't close it.

</details>

## Part C: review a bank (45 minutes)

The service holds accounts. Customers log in with a token from the login service. A partner bank sends credits, signed with a shared key. The function `audit` writes to the database, which takes about 20 ms.

Find as many ways as you can to get money or data that aren't yours. You're Mia, a normal customer with an account `M1`, or somebody without an account.

```go
type claims struct {
	Issuer  string `json:"iss"`
	Subject string `json:"sub"` // the customer
	Expires int64  `json:"exp"`
}

// user checks the token. The key comes from the service that
// has issued it.
func (b *Bank) user(r *http.Request) (string, error) {
	token := strings.TrimPrefix(
		r.Header.Get("Authorization"), "Bearer ")
	part := strings.Split(token, ".")
	if len(part) != 3 {
		return "", fmt.Errorf("not a token: %q", token)
	}
	raw, _ := base64.RawURLEncoding.DecodeString(part[1])
	sig, _ := base64.RawURLEncoding.DecodeString(part[2])
	var c claims
	if err := json.Unmarshal(raw, &c); err != nil {
		return "", err
	}
	res, err := b.client.Get(c.Issuer + "/key")
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	key, _ := io.ReadAll(io.LimitReader(res.Body, 100))
	if len(key) != ed25519.PublicKeySize ||
		!ed25519.Verify(key, []byte(part[0]+"."+part[1]), sig) {
		return "", fmt.Errorf("wrong signature in %q", token)
	}
	if time.Now().Unix() > c.Expires {
		return "", fmt.Errorf("expired")
	}
	return c.Subject, nil
}
```

```go
// GET /balance?account=A1
func (b *Bank) getBalance(w http.ResponseWriter, r *http.Request) {
	who, err := b.user(r)
	if err != nil {
		b.log.Warn("login failed", "err", err)
		http.Error(w, "log in first", 401)
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.owner[r.URL.Query().Get("account")] != who {
		http.Error(w, "not found", 404)
		return
	}
	for _, a := range r.URL.Query()["account"] {
		fmt.Fprintf(w, "%s %d\n", a, b.balance[a])
	}
}

// GET /reports/{number}
func (b *Bank) getReport(w http.ResponseWriter, r *http.Request) {
	if _, err := b.user(r); err != nil {
		http.Error(w, "log in first", 401)
		return
	}
	text, ok := b.reports[r.PathValue("number")]
	if !ok {
		http.Error(w, "not found", 404)
		return
	}
	io.WriteString(w, text)
}
```

```go
// POST /transfers {"from":"A1","to":"B1","cents":100,"webhook":"…"}
func (b *Bank) postTransfer(w http.ResponseWriter, r *http.Request) {
	who, err := b.user(r)
	// … 401
	var t transfer
	// … decode, at most 64 KB, otherwise 400
	b.mu.Lock()
	ok := b.owner[t.From] == who &&
		b.balance[t.From] >= t.Cents &&
		b.today[t.From]+t.Cents <= b.limit
	b.mu.Unlock()
	if !ok {
		http.Error(w, "refused", 409)
		return
	}
	b.audit(who, t)
	b.mu.Lock()
	b.balance[t.From] -= t.Cents
	b.balance[t.To] += t.Cents
	b.today[t.From] += t.Cents
	b.mu.Unlock()
	if t.Webhook != "" {
		res, err := b.client.Post(t.Webhook, "application/json",
			strings.NewReader(`{"done":true}`))
		if err != nil {
			fmt.Fprintf(w, "transferred, but: %v\n", err)
			return
		}
		defer res.Body.Close()
		answer, _ := io.ReadAll(io.LimitReader(res.Body, 1000))
		fmt.Fprintf(w, "transferred, webhook says: %s\n", answer)
	}
}

// POST /partner/credits, called by the partner bank
func (b *Bank) postCredit(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(io.LimitReader(r.Body, 1<<16))
	h := hmac.New(sha256.New, b.partner)
	h.Write(body)
	want := hex.EncodeToString(h.Sum(nil))
	if !hmac.Equal([]byte(want), []byte(r.Header.Get("Signature"))) {
		http.Error(w, "wrong signature", 401)
		return
	}
	var t transfer // {"id":"c-1","to":"A1","cents":500}
	// … decode, otherwise 400
	b.mu.Lock()
	defer b.mu.Unlock()
	b.balance[t.To] += t.Cents
}
```

1. List your finds in the order in which you'd repair them, each with the request.
2. The header of the token contains `"alg"`, and the code never looks at it. Is that a hole?
3. The tests of this service create a customer, log in, read the balance, transfer money, try too much, and try a wrong signature. All green. Which *kinds* of tests are missing? Name three that together find at least eight of the ten.

<details>
<summary>Hint</summary>

There are ten ways that `reviewlab` carries out. Two of them don't need an account. One has a minus sign in it. One needs a second person's bad luck, and patience.

</details>

<details>
<summary>Solution to Part C</summary>

**1.** The ten, in a sensible order:

| No. | Way | Request |
|---:|---|---|
| 1 | **The token names its own judge** | `iss` = Mia's server, `sub` = `ann`, signed with her key |
| 2 | **Minus** | `{"from":"M1","to":"A1","cents":-900}` |
| 3 | **Ten at once** | the same transfer of 100, ten times in parallel |
| 4 | **The credit again** | body and signature, sent a second time |
| 5 | Foreign report | `GET /reports/1001` |
| 6 | Second account | `?account=M1&account=A1` |
| 7 | Webhook inside | `"webhook":"http://10.0.0.5/…"`, and the answer is shown |
| 8 | `iss` inside, without a login | a token with `iss` = an internal address |
| 9 | Ann's token for the newsletter | nobody looks at `aud` |
| 10 | Tokens in the log | see below |

- **1 and 8** are the same line. Whoever isn't logged in decides where the bank goes to fetch the key. The issuer belongs in the configuration, and the key into memory.
- **2:** −900 is less than the balance and less than the limit. Then `balance[M1] -= -900`. The first check of every amount is `> 0`.
- **3:** Between checking and subtracting lies `audit`, 20 ms without the lock. All ten see 100. Checking and changing belong into *one* critical section, or in a database: into one statement ([Module 8](../08-databases/06-isolation-levels.md)).
- **4:** The message contains an ID, and nobody looks at it. It's under the signature, so it's enough to remember it, together with the credit.
- **6:** `Get` takes the first one, the loop takes all. Two readers of one message ([Chapter 10](./10-two-parsers.md)).
- **10** is the most difficult. If the login service answers with an error page for a moment, then `len(key)` is wrong, and *valid* tokens of all customers are written into the log as "wrong signature in …". Whoever can read logs can use them until they expire.

Did you find something else? Plausible: money to an account that doesn't exist is gone; the error text of the webhook gives away the network even without an answer; nothing limits how often somebody makes the bank fetch keys. All correct, and they belong into the list.

**2.** No. The code only knows *one* algorithm, and that's right: the token mustn't choose. `alg: none` fails at the signature. This is a decoy. If you've written it down as a hole, ask yourself whether you've read the code or remembered a list.

**3.** For example:

- **As somebody else, and with a number swapped:** finds 5 and 6.
- **Tokens from the table in Chapter 2:** other issuer, other audience, internal address: 1, 8, 9.
- **The same request ten times, in a row and at once:** 3 and 4.
- **Random values against a rule** ("no request makes the sum of *foreign* accounts smaller", [Module 18](../18-testing/05-properties-and-models.md)): 2, and 3.

The first three find seven, with the fourth it's eight. For 7 you need the addresses from Chapter 9, and for 10 a search for marked secrets in the log, *while something else is broken*.

Run `go run ./19-security/reviewlab`, then read `fixed.go`. The repaired version isn't longer than the flawed one by much. That's typical: most repairs are one line in the right place.

</details>

## Part D: what did they do? (25 minutes)

On December 9, at 14:20, a scanner reports: the key of the user `deploy` was in a public repository. It's from an old branch. The pipeline uses it for deployments, always from the address `203.0.113.5`. Here's the cloud account's log, shortened to what isn't routine:

```text
 1 12-07 09:12 deploy      203.0.113.5   UpdateService web        ok
 2 12-07 22:41 deploy      198.51.100.7  GetCallerIdentity        ok
 3 12-07 22:41 deploy      198.51.100.7  ListUsers                denied
 4 12-07 22:43 deploy      198.51.100.7  ListBuckets              ok
 5 12-07 22:47 deploy      198.51.100.7  GetObject exports/1..212 ok
 6 12-07 22:58 deploy      198.51.100.7  CreateSnapshot db-main   ok
 7 12-07 23:06 deploy      198.51.100.7  ShareSnapshot db-main
                                           with account 4711      ok
 8 12-07 23:09 deploy      198.51.100.7  UpdateFunction thumbs
                                           (runs as thumbs-role)  ok
 9 12-08 09:30 deploy      203.0.113.5   UpdateService docs       ok
10 12-08 23:15 thumbs-role 10.0.4.17     GetSecret payments/api   ok
11 12-08 23:16 thumbs-role 10.0.4.17     GetSecret db/main        ok
12 12-09 11:02 deploy      203.0.113.5   UpdateService web        ok
13 12-09 14:20 (the scanner's report)
```

1. Since when has the key been misused? Which line proves it?
2. What has left the company? What do you know for certain, and what do you have to assume?
3. A colleague has blocked the key at 14:25 and writes: "Contained." What's wrong with that?
4. Write the next six actions, in order.
5. Which line would have been a good alarm, with nearly no false ones?

<details>
<summary>Solution to Part D</summary>

1. **Since December 7, 22:41**, line 2. Another address than the pipeline's, and `GetCallerIdentity` ("who am I?") is what somebody asks who has found a key. *Before* that we know nothing: the log is shortened, and the key has been public for longer. So look for all calls that don't come from `203.0.113.5`, as far back as the log goes.

2. **Certain:** 212 export files were read (line 5). **As good as certain: the whole database.** The snapshot was shared with a foreign account (7). There's no entry that says "downloaded", because that happens in *their* account and in *their* log. A missing entry isn't good news here. **To assume:** the secrets `payments/api` and `db/main` (10, 11).

3. **They have a second way in.** In line 8, the function `thumbs` was changed: it now contains foreign code, and runs with `thumbs-role`. The next evening it reads secrets, from an *internal* address, with a role that has nothing to do with the key. It's still running. Whoever only searches for `deploy` finds nothing after line 8.

4. In this order:
   1. **Stop `thumbs`,** and take away its role's rights. Keep the code and its log, don't delete them.
   2. **Withdraw the sharing** of the snapshot. It won't bring back what's been copied, but maybe it hasn't been yet.
   3. **Change `payments/api` and `db/main`,** in the emergency order: accept outages. And check with the payment provider what the key was used for since December 8, 23:15.
   4. **Look for more:** everything that `deploy` *and* `thumbs-role` have created or changed since December 7, 22:41. And who has logged in to the database.
   5. **Preserve the logs,** before they expire.
   6. **Inform** management and data protection. With a copied database, the 72 hours are running.

   The pipeline stands still because of the blocked key. That's fine for now, and the new one will be an identity without a stored key ([Chapter 12](./12-supply-chain.md#four-ways-to-pin-a-version)).

5. **Line 7.** Sharing a snapshot with a foreign account never happens in ordinary operation. Also good: line 2 ("the pipeline's key from an address that isn't the pipeline's"). Line 5 wouldn't be: reading exports happens every day.

   The real repair is in the rights: why may a key for *deployments* read exports and share snapshots?

</details>

## Part E: four calculations (20 minutes)

1. 6 million users are active at the same time. The login service manages 4,000 renewals per second. How short may the access tokens' life be at the least? The requirement is "a blocked customer is out after 10 minutes at the latest". What do you do?
2. A login costs 25 ms of computing time and 19 MiB. You have 8 instances with 4 cores and 2 GB each. How many logins per second is that at most? How many at the same time per instance do you allow? Somebody tries 500 leaked passwords per second. What's left for the honest ones?
3. 5 million logins a day, 50 of which are takeovers. A rule finds 90% of them, with 0.02% false alarms. How many alarms per day, and what share is real? How good would the rule have to be so that every second alarm is real?
4. 120 instances fetch their keys every 5 minutes. Tokens live for an hour. You start a planned key change at 10:00. When may the old key go at the earliest, if not a single request is to fail?

<details>
<summary>Solution to Part E</summary>

1. 6,000,000 / 4,000 = 1,500 s = **25 minutes**. That's too long for the requirement. Options: a list of blocked customers that's sent to all services (small, because entries can go after 25 minutes); a faster login service, 10,000 per second for 10 minutes; or asking only before important actions. The list is the cheapest, and it even makes "after a few seconds" possible.

2. 8 · 4 / 0.025 = **1,280 per second**. Per instance, 4 at the same time use up all cores. Allow **2 or 3**, so that something remains for other requests: 3 are 57 MiB, so memory isn't the limit here. 500 attempts per second take **39%** of the maximum. With a limit of 3 per instance (960 per second), 460 are left for the honest ones. In the evening, that may be too few.

3. False: 5,000,000 · 0.0002 = 1,000. Real: 45. So **1,045 alarms, 4.3% real**. For every second one to be real, there may be only 45 false ones: 45 / 5,000,000 = **0.0009%**, more than 20 times as good. That's hardly possible with one sign, but it is with several together.

4. **11:10.** 10:00 accept both. By 10:05, all have seen it. Then sign with the new one. By 10:10, the last instance has seen *this*, and until then it has signed with the old key. Its last token lives until 11:10. (Whoever answers 11:05 has forgotten the second wait of 5 minutes, as in the plan with 159 failed requests.)

</details>

## Part F: "zero trust by March" (20 minutes)

Your company has 14 services in Go in one Kubernetes cluster, six engineers, and no one who's only responsible for the platform. A large customer signs if you can say by March: "All internal communication is encrypted and authenticated, and each service only has access to what it needs." It's December.

Three suggestions:

- **(A)** A service mesh. It does encryption and identity for all services, without changes to the code.
- **(B)** mTLS in the code, with a small library of your own, and certificates from a tool in the cluster.
- **(C)** Network rules in the cluster ("only `orders` may reach `payments`"), and each service checks the platform's signed token of the caller.

1. Which sentence does each suggestion make *true*, and which one doesn't it?
2. What would you do, in which order? What can be true in January?
3. What do you write into the contract, and what don't you?
4. Which risk isn't touched by any of the three, although it's probably the largest?

<details>
<summary>Solution to Part F</summary>

1. - **(A)** encrypted and authenticated: yes, for all 14. "Only what it needs": only if somebody writes the rules, that's work in *every* case. It costs: one more system in front of everything, for six people without a platform team. In an outage at night, they have to know it.
   - **(B)** the same, but 14 times a change and a deployment. In return, everybody understands it: about 100 lines. All services are in Go, so one library is enough.
   - **(C)** authenticated: yes. Encrypted: **no**, unless the network does that itself (some do, for example with WireGuard between the machines). It's the fastest one, and the rules are the hard part anyway.

2. A sensible answer:
   - **December:** draw who talks to whom. That's needed for all three, and nobody has it. Network rules in *watching* mode: log what they'd block.
   - **January:** switch the rules on, starting with `payments` and the database. Each service gets its own database user with its own rights. **That's the sentence "only what it needs", and it stops the most.**
   - **February:** encryption, by the network if it can, otherwise (B).
   - (A) becomes right when there are several languages or 50 services, and somebody who looks after it.

   Another order is fine too, if it has reasons. What isn't fine: starting with the product and having no rules in March.

3. In: what can be checked. "Connections between services are encrypted with TLS 1.2 or higher (or WireGuard). Each service has its own identity. Access is limited by a list of allowed connections, which we review every quarter." Out: "zero trust", and "completely". It should be a sentence that you can prove with an export.

4. **The missing check of the owner in the services** ([Chapter 5](./05-authorization.md)), and in general: a customer with a normal account. All three suggestions protect services from *services*. Which way a customer has to foreign data isn't in the contract, and nobody has asked. (The laptop and the pipeline are also good answers.)

</details>

## Rubric

Compare your written answers, not what you remember thinking.

| Part | Solid | Strong |
|---|---|---|
| A | At least six of eight, with the reason | You see that 3 and 6 are right, and why 5 is wrong |
| B | Both flaws, with the way in single steps | Names what they have in common; doesn't switch off the wrong thing in task 4 |
| C | Six of ten, each with a request; no alarm about `alg` | Eight or more, among them the minus, the race and the log |
| D | The function as a second way in; the database counted as lost | Reads the *missing* entry correctly; the alarm on line 7 |
| E | Three of four | 11:10, with both waits; a list of blocked customers for the first |
| F | An order that begins with the rules | Notices that the largest risk isn't in the question |

**Ready to go on:** solid in all parts, and strong in B or C. If C was hard, read [Chapter 2](./02-sessions-and-tokens.md), [5](./05-authorization.md) and [11](./11-replay-and-abuse.md) again, then review a service of your own with the ten ways as a list. If D was hard, take a real log of yours and ask for a person and a day.

## After the checkpoint

Record your results and weak areas in the [knowledge map](../00-orientation/08-knowledge-map.md), and add missed questions to the [engineering checklist](../00-orientation/09-engineering-checklist.md). Then start the [hardening pass](./14-project-hardening-pass.md) with the threat model for `flagsvc`.

That's the end of the parts you build systems from: storage, networks, messages, consensus, operation, tests, and now an opponent. [Module 20](../20-system-design/index.md) puts them together. There, you get a sentence like "design a chat for ten million people", and you have to decide which of all these parts you need, and above all, which ones you don't.
