---
title: "Configuration is input, and unvalidated input is a vulnerability"
sidebar_label: Configuration and secrets
description: Why a zero value is the most dangerous configuration default, validate-all-at-startup with errors.Join, a measured table of which output paths leak a secret through which redaction method, and reload by pointer swap, because readers of a config that is changed in place see mixtures that never existed.
---

# Configuration is input, and unvalidated input is a vulnerability

A deploy renames one key in a manifest: `max_connections` where the code reads `maxConns`. The service starts. Health checks pass, because the health check does not take a connection. Then every request is rejected, because the pool's limit is `0`. Twenty minutes later someone finds it, fixes the key, and in the same change fixes a second field that was also silently zero — the request timeout, which had been unbounded for a month and was the reason for last week's incident.

Later that quarter the same service's logs are found to contain a database password. Not because anyone logged it: a handler logged the config struct on a startup error, with `%+v`, three years ago.

Both failures share a cause: **configuration was treated as data the program owns rather than as input arriving from outside it.** Request bodies get validated, typed, and bounded; the thing that decides every bound in the service often gets `os.Getenv` and a cast. This chapter fixes that, measures the secret-leak paths precisely enough to pick a defence, and gets reload right.

:::tip[Predict first]
A secret is stored in a named string type. You add a `String() string` method returning `[REDACTED]`. Predict which of these still print the secret: `fmt.Printf("%v")`; `fmt.Printf("%+v")` on a struct containing it; `json.Marshal` of that struct; `slog` with the secret as an attribute value, on the JSON handler and on the text handler; `slog` with the *struct* as an attribute, on both handlers.

Then: a config is reloaded by assigning new values to the fields of a shared struct while eight goroutines read it. What fraction of reads see a combination of fields that was never a real configuration?
:::

## A zero value is a decision you did not make

Chapter 3 argued for types whose zero value is usable. Configuration is the exception that proves the rule, because its zero values arrive from *absence* — a missing key, a typo, an unset variable — and the program cannot tell "absent" from "deliberately zero".

`projects/labs/06-go-production/conflab`, section 2, with one field left unset:

```
  MaxConns unset (one typo in a manifest key):
    service starts happily, then: 0 accepted, 1000 rejected of 1000
  RequestTimeout unset: it is 0s. http.Client.Timeout reads that as "no limit",
    which is chapter 1's collapse, and context.WithTimeout as "already over":
    every request fails
```

The same zero has opposite meanings, and the code that reads it decides which one you get. This pool takes `MaxConns: 0` as "none" and rejects everything, while `database/sql` takes `SetMaxOpenConns(0)` as "unlimited". `RequestTimeout: 0` bounds nothing in an `http.Client` and fails every request at once in `context.WithTimeout`. All of them start cleanly, and all are the kind of outage that reads as a mystery for the first ten minutes because *the code is correct* — it is doing exactly what `0` means.

The rule follows directly:

> **For configuration, zero means "not provided", and "not provided" is either an explicit default the code states or a startup failure. It never flows into behaviour.**

Which means a config type wants the *opposite* of Chapter 3's advice: no usable zero value, a constructor that validates, and fields a caller cannot accidentally leave meaningful-but-wrong.

### Validate everything, once, at startup

```go
func (c Config) Validate() error {
    var errs []error
    if c.Addr == "" {
        errs = append(errs, errors.New("addr: required, no sensible default"))
    }
    if c.MaxConns < 1 {
        errs = append(errs, fmt.Errorf("maxConns: must be at least 1, got %d", c.MaxConns))
    }
    if c.RequestTimeout <= 0 {
        errs = append(errs, fmt.Errorf("requestTimeout: must be positive, got %s", c.RequestTimeout))
    }
    // ...
    return errors.Join(errs...)
}
```

`errors.Join` rather than an early return, because the alternative is one bad field per deploy:

```
    addr: required, no sensible default
    maxConns: must be at least 1, got 0
    requestTimeout: must be positive, got 0s
    shutdownTimeout: must be positive, got 0s
    rateLimitPerSec: must be at least 1, got 0
```

Five fields, one restart. **[Common practice]** Three properties make this worth more than it looks:

- **Fail before serving, not on first use.** A bad value found by the first request that needs it is an incident; found before the listener opens, it is a failed deploy that a rollout strategy handles automatically. This is the single highest-value habit in the chapter.
- **Name the field and show the value.** `maxConns: must be at least 1, got 0` locates the typo; `invalid configuration` does not.
- **Validate relationships, not just fields.** `ShutdownTimeout` must fit inside the orchestrator's grace period ([Module 05, graceful shutdown](../05-go-concurrency/10-graceful-shutdown.md)); the per-attempt timeout must be less than the request deadline (Chapter 1's measured misconfiguration); `MaxIdleConns` must not exceed `MaxOpenConns` (Chapter 9). Cross-field rules are where real misconfigurations live, and no schema validator catches them for you.

### Sources and precedence

Precedence is worth one decision, made once, and then documented in the same file as the code that implements it: **defaults in code, overridden by a config file, overridden by environment variables, overridden by flags.** Flags last because they are the most specific and the most temporary; defaults in code rather than in a file because a file can go missing and code cannot.

Two things to resist. **Resist reading `os.Getenv` anywhere but the config package** — a `os.Getenv("FEATURE_X")` deep in a handler is configuration that no validation, no documentation and no startup log knows about. And **resist a config struct that mirrors the environment**: parse into typed fields (`time.Duration`, not `int` seconds; `netip.AddrPort`, not `string`), because parsing is validation, and a `time.Duration` field cannot be accidentally interpreted as milliseconds.

The 12-factor "store config in the environment" rule is worth classifying: it is a **historical artifact** that generalized into dogma. It was written for a PaaS where the environment was the only injection mechanism available, and it is silent on validation, typing, structure (environment variables are a flat string map, so anything nested becomes `DB_0_HOST`), and secrets — which are the parts that break services. Take from it the useful half: configuration comes from the deployment, not from the build.

## Which paths leak a secret

Redacting a secret is usually done by adding a `String()` method and moving on. `conflab`'s first section tests seven type shapes against seven output paths and finds that every single-method defence leaks:

| type | `fmt %v` | `fmt %+v` in struct | `json.Marshal` | slog JSON, value | slog JSON, struct | slog text, value | slog text, struct |
|---|---|---|---|---|---|---|---|
| plain string | **LEAK** | **LEAK** | **LEAK** | **LEAK** | **LEAK** | **LEAK** | **LEAK** |
| `+ String()` | ok | ok | **LEAK** | **LEAK** | **LEAK** | ok | ok |
| `+ LogValue()` | **LEAK** | **LEAK** | **LEAK** | ok | **LEAK** | ok | **LEAK** |
| `+ MarshalJSON()` | **LEAK** | **LEAK** | ok | ok | ok | **LEAK** | **LEAK** |
| all three | ok | ok | ok | ok | ok | ok | ok |
| unexported field `+ String()` | ok | ok | ok | ok | ok | ok | ok |
| behind a pointer `+ String()` | ok | ok | ok | ok | ok | ok | ok |

The mechanism, which is what makes the table predictable rather than something to memorize: **each method defends only the paths that call it.** `fmt` calls `String`; `encoding/json` calls `MarshalJSON`; `slog`'s text handler falls back to `fmt` and its JSON handler to `encoding/json`. **[Implementation detail]** Go 1.26: `LogValue` is consulted for a top-level attribute *value* and **not** for a field inside a struct that `slog` is formatting, which is why the `LogValue`-only row leaks on both `struct` columns — and why a `LogValuer` secret is still exposed the moment someone logs the config object rather than the field.

Three shapes pass all seven columns. Two more output paths separate them:

| type | `fmt %#v` | `fmt %+v`, secret in a lower-case field | slog text, the same struct |
|---|---|---|---|
| all three methods | **LEAK** | **LEAK** | **LEAK** |
| unexported field `+ String()` | **LEAK** | **LEAK** | **LEAK** |
| behind a pointer `+ String()` | ok | ok | ok |

`%#v` never calls `String`; it prints Go syntax, values included. The lower-case field is the more common accident: somebody logs a `client` whose field `password` holds the secret. It is a widespread belief that `fmt` cannot see unexported fields. It prints them, by reflection. What it cannot do is call a *method* on a value that it found in one, so the redaction is skipped exactly there. (`encoding/json` really does ignore them.)

So use a type that is harmless even when nobody calls its methods:

```go
type Secret struct{ v *string }

func NewSecret(s string) Secret { return Secret{v: &s} }

func (Secret) String() string { return "[REDACTED]" }

// Reveal is the only way out, and it is greppable.
func (s Secret) Reveal() string {
    if s.v == nil {
        return ""
    }
    return *s.v
}
```

Where `fmt` does not call `String`, it prints the address of the string, and `encoding/json` writes `{}`. The named string type with three methods is the right choice only when the value must already be a string for an existing API. Neither is a proof: a dumper that follows pointers, like `go-spew`, still prints the secret, so keep a test that runs your real config type through your real output paths.

Two further rules that the table does not show:

- **`Reveal()` is the audit surface.** One greppable method name means "where does this secret reach the outside" is a code search, which is the question you want answerable during an incident.
- **Secrets do not belong in the config struct's own `String()`.** Writing a custom `String()` for the whole config to hide one field is how a *new* secret field gets exposed six months later: the redaction lives on the field's type, where a new field of that type gets it for free.

Beyond redaction, the two things that matter most are boring: **keep secrets out of the image and out of the command line** (`/proc/<pid>/cmdline` is world-readable, so a flag is visible to every process on the host — Module 02), prefer a mounted file or a secret manager over an environment variable (the environment is inherited by every child process and dumped by many crash handlers), and **support rotation from the start**, which is the reload problem below. [Module 19](../19-security/06-secrets.md) takes up key management properly.

## Reload: swap a pointer, never mutate

A reloadable config has two readers' requirements that are easy to miss: a request must see **one** generation of the config, and it must see it **whole**. Mutating a shared struct's fields satisfies neither. `conflab`'s third section, eight readers and a writer alternating between two valid configurations:

```
  mutate in place: 1774191 reads, 1173797 of them a mix of two generations (66.16%)
  swap a pointer:  2874017 reads, 0 of them a mix of two generations (0.00%)
```

**In this run, two thirds of the reads saw a configuration that was never real**: host from one generation, port from the other. The share depends on how the goroutines happen to be scheduled; twelve later runs gave between 2% and 41%. The pointer had none in any run. And it is a data race, reported immediately under `-race`:

```
WARNING: DATA RACE
Write at 0x00c000016048 by goroutine 16:
  main.reload.func2()
      .../conflab/main.go:282
Previous read at 0x00c000016048 by goroutine 10:
  main.reload.func1()
      .../conflab/main.go:269
```

Be honest about what these percentages are: the writer in that lab reloads in a tight loop, to make the window measurable. They are not a rate you would see in production. A real reload happens once a minute, and the probability that a given read is torn is then negligible — which is precisely what makes it dangerous. It is a rare, silent, unreproducible wrong answer: a request served against half of the old config and half of the new, with no error, no log line, and nothing to find afterwards. "Unlikely per read" multiplied by millions of reads and a year is not a small number.

The fix is three lines and has no performance cost worth discussing ([Module 04, atomics](../04-go-runtime/08-atomics-and-the-memory-model.md) measured `atomic.Pointer` loads as indistinguishable from unshared reads):

```go
type Store struct{ v atomic.Pointer[Config] }

func (s *Store) Load() *Config { return s.v.Load() }

// Reload validates the new configuration *before* publishing it, so a bad file
// leaves the running config in place.
func (s *Store) Reload(next Config) error {
    if err := next.Validate(); err != nil {
        return fmt.Errorf("reload rejected, keeping current config: %w", err)
    }
    s.v.Store(&next)
    return nil
}
```

Three rules complete it:

- **The published config is immutable.** Nothing mutates a `*Config` after `Store`; a reload builds a new one. Replace, never modify ([Module 04, chapter 8](../04-go-runtime/08-atomics-and-the-memory-model.md)'s rule for `atomic.Pointer`).
- **A request loads once and uses that snapshot throughout.** `cfg := s.Load()` at the top of the handler, not `s.Load().Timeout` at four call sites — otherwise a mid-request reload gives one request two generations, which is the tearing problem one level up.
- **Validation happens before publication, and a rejected reload is a logged metric, not a crash.** A running service with a stale-but-valid config is strictly better than one that exits because someone saved a broken file.

And the hard part, which pointer-swapping does not solve: **not everything can be changed at runtime.** A new `MaxOpenConns` must be applied to the live pool (`db.SetMaxOpenConns`, Chapter 9); a new listen address cannot be applied at all. Split the config explicitly into reloadable and startup-only, validate on reload that no startup-only field changed, and log loudly when one did — silently ignoring it is how a team concludes that reload is unreliable.

## What breaks this design?

- **Fail-fast on startup turns a config error into a restart loop.** With a rolling deploy that is correct — the rollout halts and the old pods keep serving. With everything restarted at once, or with a config *file* that changes under a running fleet, fail-fast converts a bad value into a total outage. The mitigation is a validated reload that keeps the last good config, which is why both mechanisms exist. [Module 21](../21-production-engineering/05-flags-and-configuration.md) tries it with twelve wrong files.
- **Validation is code, so it drifts from the schema someone else validates against.** A platform team's JSON schema and your `Validate()` will disagree eventually, and the disagreement surfaces as a deploy that passes CI and fails at startup. Generating one from the other is the only durable fix, and it is a real cost.
- **Redaction protects logs, not memory.** A secret is still in the heap, in a core dump, and in a profile. `Reveal()` makes the exposure greppable; it does not make it small. Material that must not exist in process memory needs a different design (an external signer, short-lived tokens) — [Module 19](../19-security/06-secrets.md#what-does-a-program-still-know).
- **`atomic.Pointer` gives atomicity, not coordination.** If two config fields must change together *across services*, a pointer swap in each one does not make the change simultaneous. That is a distributed-configuration problem (Modules 11 and 13), and it is the reason project P2.1 has versioned configs and watch semantics rather than a file.
- **Typed configuration fights dynamic feature flags.** Flags change many times a day, are often per-user, and want a different mechanism from a validated startup struct — which is exactly the project at the end of this module.

## Experiment

The claims under test: *one unset field starts the service and rejects every request; `errors.Join` reports all bad fields at once; a redaction method defends only the paths that call it, and no method defends `%#v` or a lower-case field; mutating a shared config tears reads and is a data race, while a pointer swap tears none.*

```bash
cd projects
go run ./labs/06-go-production/conflab
go run -race ./labs/06-go-production/conflab -reload
```

Predict, then measure:

1. Give the type with all three methods a `GoString` method as well. Predict which of the three leaks in the second table it closes, then run it. Which cells can no method close?
2. Add a secret field to the `Config` struct in section 2 and print the whole config with `%+v` on a validation failure — the real-world leak. Then rename the field to lower case and print again, with each of the three types.
3. Reduce the reload writer to one swap per 10 ms. Predict the torn-read percentage, then measure it. At what writer interval does the mutate-in-place version start to look safe, and why is that the most dangerous possible result?
4. In the pointer-swap version, make the reader call `cfg.Load()` twice — once for the host, once for the port. Predict the torn-read count before running. This is the bug that survives adopting `atomic.Pointer`.
5. Add a startup-only field (`Addr`) and implement the rule from this chapter: a reload that changes it is rejected with a named error. Then decide what the service should do if the operator does it anyway, and defend the choice.

## Exercises

1. **Code review.** Reject or accept, with reasons: `port, _ := strconv.Atoi(os.Getenv("PORT"))`; `timeout := time.Duration(cfg.TimeoutMS) * time.Millisecond` where `TimeoutMS` is an `int` read from the environment; `if os.Getenv("DEBUG") != "" { log.SetLevel(slog.LevelDebug) }` inside a handler package; `db.SetMaxOpenConns(cfg.MaxConns)` with no validation.
2. **Design.** Design the config type for a service with 20 settings of which 6 are reloadable, 2 are secrets, and 3 have cross-field constraints. Give the type, the precedence order, the validation entry point, and how a reload rejects a change to a startup-only field.
3. **Debugging.** A service works in staging and rejects every request in production. Both run the same image. Give the four-step sequence to find the cause in under five minutes, and the single log line at startup that would have made it a ten-second diagnosis.
4. **Estimation.** A fleet of 200 pods reloads config from a file every 30 s. Each pod serves 150 requests/s, and the reload writes 6 fields non-atomically with a tearing window of roughly 100 ns. Estimate torn requests per day across the fleet. Then say why the number being small does not settle the question.
5. **Implementation.** Implement `Secret` behind a pointer, with `String`, `LogValue`, `MarshalJSON`, `UnmarshalJSON` and `Reveal`, plus a test that asserts the secret appears in none of the output paths from the two tables. The test is the deliverable: extend it whenever someone finds a new path.
6. **Failure injection.** In a service you have, set one numeric config field to zero and start it. Record how far it gets, what it logs, and how long you would need to diagnose it from the logs alone. That gap is the chapter's argument.

## Common misconceptions

- **"A sensible zero value makes config robust."** The opposite: for configuration, zero means "absent", and `MaxConns: 0` rejected 1000 of 1000 requests while the service reported itself healthy.
- **"Validation at first use is good enough."** It converts a failed deploy into a production incident. The listener should not open before the config is known good.
- **"Adding `String()` redacts a secret."** It leaks through `json.Marshal` and `slog`'s JSON handler — measured. Even all three methods leave `%#v` and lower-case fields open.
- **"`fmt` cannot print an unexported field."** It can, and it then skips your `String` method, because reflection may not call methods on such a value. Keep the secret behind a pointer.
- **"`LogValue` is the modern way to redact."** It is consulted for a top-level attribute value and skipped for the same secret inside a struct, on both handlers. Logging `cfg` instead of `cfg.Password` defeats it.
- **"Environment variables are the secure place for secrets."** They are inherited by children, visible in many crash dumps and process inspectors, flat, and untyped. They are a *deployment* mechanism, not a security one.
- **"Reload is just assigning new values."** Measured: between 2% and 66% of reads saw a configuration that never existed, and the race detector flags it. Swap an immutable snapshot.
- **"A rare race is an acceptable race."** A rare, silent wrong answer with no error and no log is worse than a frequent loud one, because nothing will ever lead you to it.

## Interview perspective

Configuration rarely gets a question of its own, which is why volunteering it in a design answer is effective: saying that the service validates its whole configuration before opening the listener, and that a reload is a validated pointer swap of an immutable snapshot, communicates operational experience in two sentences. The secret-redaction table is a good source of a precise, checkable detail — that a `String()` method does not protect `json.Marshal` is the kind of thing people learn by having leaked something. Expect "how do you handle feature flags / dynamic config", where the strong answer separates startup configuration (typed, validated, fail-fast) from flags (dynamic, defaulted, fail-open) and names the different failure modes. If asked about 12-factor, the useful answer classifies it rather than endorsing it: configuration comes from the deployment, but the environment as a flat untyped string map is the weakest part of the idea.

## Solution to the prediction

Adding `String()` leaves the secret visible to **`json.Marshal`, `slog`'s JSON handler as a value, and `slog`'s JSON handler as a struct field** — three of seven paths. It does protect `fmt %v`, `fmt %+v`, and both `slog` *text* paths, because the text handler falls back to `fmt`. `LogValue()` alone protects only the two top-level `slog` cases and leaks the struct cases on both handlers; `MarshalJSON()` alone protects the three JSON paths and leaks every `fmt` path. All three methods together redact all seven, and so does a struct with a `String` method, but `%#v` and a lower-case field defeat both. A secret **behind a pointer** survives those as well.

The reload: **66% of 1.77M reads** saw a mix of two generations in the recorded run and 2% to 41% in later ones (0 of 2.87M with a pointer swap), and the race detector reports it as a data race. The writer runs in a tight loop; at a realistic cadence it becomes rare, silent, and unreproducible, which is worse.

## Summary

- Configuration is input. Parse it into typed fields, validate every field and every cross-field relationship, and fail before the listener opens — one mistyped key left `MaxConns` at 0 and rejected 1000 of 1000 requests with the service reporting healthy.
- Use `errors.Join` so one restart reports all five bad fields instead of one per deploy, and always name the field and show the value.
- Precedence, decided once: defaults in code, then file, then environment, then flags. `os.Getenv` appears only in the config package.
- A redaction method defends only the paths that call it: `String()` leaks `json.Marshal` and slog-JSON; `LogValue` leaks the same secret inside a struct; `MarshalJSON` leaks every `fmt` path, and no method protects `%#v` or a lower-case field. Keep the secret **behind a pointer**, with a `String()` and one greppable `Reveal()`, and test it against your real output paths.
- Reload by swapping an immutable snapshot into an `atomic.Pointer`, validated before publication, keeping the last good config on failure. Mutating in place tore 2% to 66% of the reads and is a data race; a handler must `Load()` once and use that snapshot.
- Split reloadable from startup-only fields explicitly, and reject (loudly) a reload that changes a startup-only one.

## Further reading

- [`log/slog`: `LogValuer` and `ReplaceAttr`](https://pkg.go.dev/log/slog#LogValuer) — Go team (docs). The two mechanisms for keeping values out of logs, and the precise rules for when `LogValue` is consulted — which the table above probes.
- [The Twelve-Factor App, III. Config](https://12factor.net/config) — Adam Wiggins (docs). Worth reading as the source of the convention, and worth reading critically: note what it does not mention.
- *Why your service should fail fast on bad configuration* — in [Release It!](https://pragprog.com/titles/mnee2/release-it-second-edition/), ch. on Stability Patterns — Michael Nygard (book). The failure-mode argument for startup validation, with incident narratives.
- [`atomic.Pointer`](https://pkg.go.dev/sync/atomic#Pointer) — the Go source and Module 04, chapter 8 (source). Why swapping an immutable snapshot is both correct and effectively free for readers.
