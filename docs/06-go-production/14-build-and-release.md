---
title: "The artifact should be able to tell you what it is"
sidebar_label: Build and release
description: Reproducibility decided by comparing hashes (-trimpath is the difference), -s -w saving 31% and what it does not cost, static versus dynamic linking and what breaks a scratch image, cross-compilation as two variables, and base images spanning 22×.
---

# The artifact should be able to tell you what it is

An incident is traced to a behaviour that exists in no commit on `main`. The deployed image was built from a developer's laptop with uncommitted changes, three weeks ago, and the build log is gone. Nobody can establish what is running, so the investigation stops and the fix is a guess.

A second team has the opposite problem with the same cause: their binary is byte-for-byte different every time CI runs, so "is this the artifact we tested" is unanswerable, and a supply-chain review they need to pass asks exactly that.

Both are build-time problems with build-time answers, and all of them are flags that already exist. This chapter measures what each one does.

:::tip[Predict first]
(1) `go build` the same source twice in the same directory, then once in a different directory. Which pairs produce byte-identical binaries, and which flag decides it?

(2) `-ldflags "-s -w"` on a 5 MiB binary: predict the saving, and what you give up.

(3) `CGO_ENABLED=0` versus `=1` for a program importing `net/http`: predict which is statically linked, and what that decides about your container image.

(4) The identical static binary in `scratch`, `alpine:3.21` and `debian:bookworm-slim`. Predict the three image sizes.
:::

## Reproducibility is one flag, and it is not the one people guess

`projects/labs/06-go-production/buildlab` builds and compares SHA-256 hashes:

```
  two builds, same directory, -trimpath:        dcd89004be459e93 vs dcd89004be459e93  -> identical
  same source, different directory, -trimpath:  dcd89004be459e93 vs dcd89004be459e93  -> identical
  same source, different directory, no trimpath: d3669402d44e1235 vs 31bbc1fa445ae952  -> DIFFERENT
  -X main.Version differing:                     90985dc448c5165c vs 5d064658f061c015  -> DIFFERENT
```

Go builds are **deterministic by default** — the same inputs give the same bytes, with no timestamps and no randomized ordering. The input people forget is the **absolute path of the build directory**, which the compiler records for stack traces and debug info. `-trimpath` removes it, and that single flag is the difference between "identical on every machine" and "different in every CI workspace".

So a reproducible Go build needs exactly: the same source, the same **toolchain version**, the same flags, `-trimpath`, and no embedded timestamp. The toolchain pin is the one people leave out, and `go.mod`'s `toolchain` directive plus `GOTOOLCHAIN` is how you get it — a Go 1.26.5 and a Go 1.26.6 build of one commit are different binaries, correctly.

Deliberate non-determinism is still available and desirable: the version stamp above changes the bytes, which is what makes the artifact identifiable. Reproducibility means *given the same inputs including the stamp*, not "always the same bytes".

## Size, and what the saving costs

```
  default                            5.00 MiB   +0.0%
  -ldflags "-s -w"                   3.44 MiB  -31.3%
  -trimpath                          4.96 MiB   -0.9%
  -trimpath -ldflags "-s -w"         3.40 MiB  -32.1%
  -buildvcs=false                    5.00 MiB   +0.0%
```

**31% from `-s -w`** — `-s` drops the symbol table, `-w` the DWARF debug information. It is often said that this costs you readable stack traces and profiles. It does not. The lab builds a stripped program that profiles itself and then panics:

```
  panic: runtime error: integer divide by zero

  goroutine 1 [running]:
  main.applyDiscount({0x0?, 0x0, 0x242?})
      crasher/main.go:16 +0x9d
  main.main()
      crasher/main.go:25 +0x91
  go tool pprof -top:
        flat  flat%   sum%        cum   cum%
       270ms 90.00% 90.00%      290ms 96.67%  main.applyDiscount
  go tool nm: reading crasher: no symbol section
```

**[Implementation detail]** Go 1.26: the runtime carries its own table of functions, files and lines (the *pclntab*), because it has to walk stacks for the garbage collector and for `runtime.Callers`. The linker keeps that table, and `runtime/pprof` writes the names into the profile. What you lose is everything that reads the ELF symbols or DWARF from the file: Delve, `go tool nm` and `objdump`, `pprof`'s assembly view, and `perf`, whose frames become bare addresses.

**[Trade-off]** So the question is only whether you will ever attach a debugger, open a core dump, or run `perf` against this binary. If you might, keep the symbols: 1.5 MiB on an image that you pull once per deploy is cheap. If not, stripping costs a service nothing. A middle way is to ship the stripped binary and to store the unstripped one of the same commit next to the build.

The sizes also say something about Go binaries generally: a program importing `net/http` is 5 MiB before you write any logic, because the runtime, the scheduler, the GC and the whole `net/http` tree are statically included. There is no 500 KB Go service, and chasing one is not a productive use of time — Chapter 2's dependency-count measurements are the useful lever, not link flags.

## Static or dynamic, and what it decides downstream

```
  CGO_ENABLED=0                      4.89 MiB  statically linked
  CGO_ENABLED=1 (default here)       4.96 MiB  dynamically linked
```

The same source, one environment variable, two fundamentally different artifacts. With cgo enabled and a C compiler present, importing `net` (which `net/http` does) pulls in the system resolver and the binary links against libc — [Module 05, Chapter 7](../05-go-concurrency/07-deadlocks-livelocks-starvation.md) bisected exactly this while hunting a silenced deadlock detector.

The consequences are all downstream:

- **A dynamically linked binary needs a compatible libc in the image.** Copy it into `scratch` and it fails at startup with no useful message; build it on Debian and run it on Alpine (musl) and it fails the same way. This is the most common "works on my machine" in Go deployment.
- **Cross-compilation stops being free.** `CGO_ENABLED=0` cross-compiles to anything; with cgo you need a cross C toolchain per target.
- **DNS resolution behaviour changes.** The pure-Go resolver and the cgo resolver differ in how they read `/etc/nsswitch.conf`, handle search domains and time out ([Module 03, DNS](../03-networking/06-dns.md)), which is a real behaviour difference and not just a packaging one.

**[Common practice]** `CGO_ENABLED=0` for a Go service unless you need a C dependency, and then build and run on the same libc. The 1.4% size difference is irrelevant; the predictability is the point.

## Cross-compilation is two environment variables

```
  GOOS=linux    GOARCH=amd64      3.35 MiB
  GOOS=linux    GOARCH=arm64      3.19 MiB
  GOOS=darwin   GOARCH=arm64      3.24 MiB
  GOOS=windows  GOARCH=amd64      3.50 MiB
```

Four platforms from one machine with nothing installed, because the toolchain carries every target. Worth noticing because it changes what a release pipeline has to be: no build matrix of machines, no containers per target, one job emitting every artifact — and it is the strongest practical reason to keep `CGO_ENABLED=0`, since cgo takes all of it away.

`GOARCH=amd64` has a sub-setting worth knowing: `GOAMD64=v1` (the default, visible in the build info below) targets the original instruction set. `v3` enables AVX2 and friends for measurable gains on modern CPUs and a binary that will not start on older ones — a deployment decision rather than a build one.

## The artifact describes itself

```
  path    buildlab
  mod     buildlab        (devel)
  build   -buildmode=exe
  build   -compiler=gc
  build   -trimpath=true
  build   CGO_ENABLED=1
  build   GOARCH=amd64
  build   GOOS=linux
  build   GOAMD64=v1
```

And, when built inside a repository rather than a temp directory, the part that answers the opening story:

```
  mod     backend-mastery/labs    (devel)
  build   vcs=git
  build   vcs.revision=fa6502d71eb97d3ec97a0fc6e3086956819f8597
  build   vcs.time=2026-10-02T22:58:47Z
  build   vcs.modified=true
```

**[Implementation detail]** Go 1.26 stamps this automatically (`-buildvcs=auto`), and `vcs.modified=true` is the flag that says the tree was dirty — exactly the fact the incident in the opening paragraph needed. `go version -m <binary>` reads it from any Go binary, and so does `govulncheck -mode=binary` (Chapter 13), which is why "what is deployed" is answerable from the artifact rather than from a build log you have to trust.

Two things it does *not* contain, worth knowing precisely:

- **`-ldflags -X` values are not in the build info of a `-trimpath` build.** `-X main.Version=1.4.2` sets a variable, which the program can print. `go version -m` shows the whole `-ldflags` line only without `-trimpath`, because the flags may contain paths. If you want a human-readable version, stamp it *and* expose it (a `/version` endpoint, a startup log line, a metric label from Chapter 11).
- **The module version is `(devel)` here because of the repository's shape.** Since Go 1.24, `go build` derives the main module's version from Git: `v1.2.3` on a tagged commit, a pseudo-version like `v0.0.0-20261002225847-fa6502d71eb9` otherwise, each with `+dirty` for a modified tree. **[Implementation detail]** It does so only if the root of the repository has a `go.mod`, and this book's does not. In a normal service repository you get the version for free. The VCS revision is there in both cases.

The release-metadata shape that follows:

```go
var Version = "dev" // -ldflags "-X main.Version=$(git describe --tags --always --dirty)"

func buildInfo() (rev string, dirty bool) {
    info, ok := debug.ReadBuildInfo()
    if !ok {
        return "", false
    }
    for _, s := range info.Settings {
        switch s.Key {
        case "vcs.revision":
            rev = s.Value
        case "vcs.modified":
            dirty = s.Value == "true"
        }
    }
    return rev, dirty
}
```

Log that at startup and expose it as a metric label, and the first question of every incident is answered in one query.

## Images: 22× for the same binary

```
  scratch                3,514,530 bytes
  alpine:3.21           11,312,073
  debian:bookworm-slim  78,348,573
```

The identical static binary, three bases, **22× between the extremes**. What each buys:

- **`scratch`** is the binary and nothing else: no shell, no package manager, no libc, and therefore no CVEs from any of them — the smallest attack surface available. The costs are real: no CA certificates (copy `/etc/ssl/certs/ca-certificates.crt` in, or outbound TLS fails with an opaque error), no `/etc/passwd` (so a numeric `USER` only), no timezone database, and **no shell when you need to debug**.
- **`gcr.io/distroless/static`** is the usual middle: CA certificates, timezone data, `/etc/passwd` and a nonroot user, still no shell. For most services this is the right default — it removes `scratch`'s three footguns and keeps the attack surface.
- **`alpine`** adds a shell and `apk` for about 8 MB, which is a genuine operational convenience and a package manager inside your production image. Note it is musl-based, so it needs a musl-compatible binary.
- **`debian:bookworm-slim`** is 78 MB and a full userland, justified when you need system packages.

The multi-stage Dockerfile that produces the first of these:

```dockerfile
FROM golang:1.26.6 AS build
WORKDIR /src
# Dependencies first, so a code change does not re-download the module cache.
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG VERSION=dev
RUN CGO_ENABLED=0 go build -trimpath \
      -ldflags "-X main.Version=${VERSION}" -o /out/app ./cmd/app

FROM gcr.io/distroless/static:nonroot
COPY --from=build /out/app /app
USER nonroot:nonroot
ENTRYPOINT ["/app"]
```

A tag can move, even `1.26.6`; add the digest (`golang:1.26.6@sha256:…`) if you need the same bytes next year. And check that `.dockerignore` does not exclude `.git`, or the VCS stamps from the last section are missing in the image.

Four details that matter and are usually missing: **`go mod download` before `COPY . .`** so the layer cache works; **`CGO_ENABLED=0`** so the binary runs in a base with no libc; **`-trimpath`** so the image is reproducible; and **a non-root user**, because the default is root and nothing requires it. Module 02's PID 1 rules apply to `ENTRYPOINT` — exec form, so the process receives `SIGTERM` and Module 05's shutdown sequence runs.

## What breaks this design?

- **A reproducible binary is not a reproducible image.** Base-image tags move, `apt-get` resolves differently by the day, and layer timestamps vary. Pinning a base by digest and using a build tool with reproducible layers (`ko`, Buildah with `--timestamp`, Bazel) is a separate project from `-trimpath`.
- **`scratch` and distroless make debugging an architectural decision.** With no shell, `kubectl exec` is useless; you need ephemeral debug containers, a sidecar, or good enough telemetry (Chapter 11) that you do not need to get inside. Teams discover this during their first incident.
- **A stripped binary cannot be debugged later.** Profiles and stack traces survive `-s -w`; Delve, core dumps and `perf` do not. If you strip, archive the unstripped build of the same commit.
- **`CGO_ENABLED=0` is not always available.** SQLite, some crypto libraries, and anything wrapping a C API force cgo, and then libc compatibility, cross-compilation and image choice all become constrained together.
- **Version stamping is a convention with no enforcement.** Nothing fails a build that forgets `-ldflags -X`, so the artifact quietly says `dev`. The VCS stamps are automatic and therefore more trustworthy than the stamp you remembered to pass.
- **`GOAMD64=v3` is a cliff, not a slope.** A binary built for it refuses to start on an older CPU (`This program can only be run on AMD64 processors with v3 microarchitecture support.`) rather than degrading, which makes it a poor default for a heterogeneous fleet.

## Experiment

The claims under test: *`-trimpath` is what makes a build reproducible across directories; `-s -w` saves ~31% and keeps stack traces and profiles readable; `CGO_ENABLED` decides static versus dynamic; cross-compilation needs no toolchain; and the same binary spans 22× across base images.*

```bash
cd projects
go run ./labs/06-go-production/buildlab
```

Predict, then measure:

1. Build with `-ldflags "-s -w"` and take a CPU profile of the result. What do the frames look like? Then try `go tool pprof -disasm`, `go tool nm` and Delve on the same binary. That is the cost of the 31%.
2. Build with `CGO_ENABLED=1` and copy the binary into a `scratch` image. Predict the error message before you run it; it is the one you will meet in a real pipeline.
3. Build the same commit under two toolchain versions (`GOTOOLCHAIN=go1.26.5` and `go1.26.6`) with `-trimpath` and compare hashes. Predict the result, then say what that implies for a reproducible-build claim in a compliance document.
4. Add `-ldflags "-X main.Version=1.0.0"` and check whether it appears in `go version -m`, with and without `-trimpath`. Then find where it is always readable.
5. Copy CA certificates into the `scratch` image and make the program perform an HTTPS request. Confirm it fails without them and succeeds with them.
6. Build with `GOAMD64=v3` and run it on the oldest machine you have access to. Record the failure mode, not just whether it works.

## Exercises

1. **Design.** Specify the release pipeline for a Go service: build flags, artifact naming, how the version and commit reach the binary, the base image with a justification, and how an operator determines what is running in production at 3 a.m.
2. **Code review.** Name the defect: a Dockerfile with `COPY . .` before `go mod download`; `FROM golang:latest`; `ENTRYPOINT sh -c "/app"`; a build without `-trimpath` in a pipeline claiming reproducibility; `USER` omitted; `-ldflags "-s -w"` on a service whose runbook says "attach Delve to the core dump".
3. **Estimation.** 40 services deploy 12 times a day each, pulling images across a region. Compute daily bytes pulled for `debian:bookworm-slim` versus distroless, assuming only the app layer changes and the base is cached on 70% of nodes. State what dominates.
4. **Debugging.** A binary works in CI and exits immediately in production with no log output. The only difference is the base image. Give the two most likely causes, the command that distinguishes them, and the fix for each.
5. **Implementation.** Add to a service of yours: `-trimpath`, VCS-stamped build info exposed at `/version` and as a metric label (Chapter 11), and a startup log line reporting revision and dirty state. Then verify with `go version -m` on the built artifact.
6. **Reasoning.** Go builds are deterministic by default yet two machines produced different binaries. Explain the mechanism, and say why Go chose to embed the thing that caused it.

## Common misconceptions

- **"Go builds are not reproducible."** They are deterministic by default; the usual difference is the absolute build directory, and `-trimpath` removes it — measured, identical hashes across directories with it and different without.
- **"`-trimpath` is a size optimization."** It saved 0.9%. It is a reproducibility and privacy flag (it also keeps your home directory out of stack traces).
- **"`-s -w` makes stack traces and profiles unreadable."** It does not: both use the runtime's own table, which stays. Debuggers, core dumps and `perf` are what you lose.
- **"`CGO_ENABLED=0` is a micro-optimization."** It is the difference between a statically linked binary that runs anywhere and a dynamically linked one that needs a matching libc — the most common cause of a binary that works in CI and not in a `scratch` image.
- **"`scratch` is simply the best base image."** It has no CA certificates, no timezone data, no `/etc/passwd` and no shell. Distroless fixes the first three for about nothing.
- **"A reproducible binary means a reproducible image."** Base tags move and layer metadata varies; image reproducibility is a separate problem with separate tools.
- **"The version is whatever CI put in the tag."** Unless stamped, the binary says `dev` and the module says `(devel)`. The automatic VCS stamps — including `vcs.modified=true` — are the trustworthy part, because nobody has to remember them.

## Interview perspective

Build and release questions are a quick way to show operational experience. The strongest specifics: that `-trimpath` is what makes builds reproducible across machines and that the toolchain version must be pinned too; that `-s -w` trades 31% of the size for debuggers and `perf`, and not for stack traces or `pprof`, which many people get wrong; that `CGO_ENABLED=0` is what lets a binary run in a base image with no libc, and that importing `net` is enough to make a build cgo; and that `go version -m` reads the commit and the dirty flag out of a deployed artifact. The question behind all of them is usually "how do you know what is running in production", where the strong answer is the artifact itself rather than a deploy log. Expect a follow-up on debugging a distroless container, where the honest answer names ephemeral debug containers and says that the real mitigation is telemetry good enough that you do not need a shell.

## Solution to the prediction

(1) **Two builds in the same directory are identical; the same source in a different directory is identical only with `-trimpath`** and different without it. `-trimpath` is the flag, because the compiler otherwise records the absolute build path.

(2) **31.3%** — 5.00 MiB to 3.44 MiB. What you give up is the symbol table and DWARF: Delve, core dumps, `go tool nm`, `perf`. Stack traces and `pprof` profiles stay readable, because the runtime has its own table.

(3) **`CGO_ENABLED=0` is statically linked** (4.89 MiB), `=1` is dynamically linked (4.96 MiB). The dynamic binary needs a compatible libc in the image, so it will not run in `scratch` and will not run on musl if built against glibc.

(4) **scratch 3,514,530 bytes; alpine:3.21 11,312,073; debian:bookworm-slim 78,348,573** — about 22× between the extremes for the identical binary.

## Summary

- Go builds are deterministic; `-trimpath` plus a pinned toolchain version is what makes them reproducible across machines. Measured: identical hashes across directories with it, different without.
- `-s -w` saves 31% and removes what debuggers and `perf` need. Stack traces and `pprof` keep working. Strip a shipped CLI; for a service, decide whether you will ever need Delve or a core dump.
- `CGO_ENABLED=0` yields a static binary that runs in any base image and cross-compiles to anything; `=1` needs a matching libc and a cross C toolchain. Importing `net` is enough to make a Linux build cgo when a C compiler is present.
- Cross-compilation is `GOOS` and `GOARCH`, with no toolchain to install — one of Go's largest operational advantages, and one that cgo removes.
- `go version -m` reads build settings, dependency versions and VCS stamps (`vcs.revision`, `vcs.modified`) out of any Go binary, so "what is deployed" is answerable from the artifact. `-ldflags -X` values are not there in a `-trimpath` build — stamp them and expose them.
- The same binary spans 22× across base images. Distroless is the usual right default; `scratch` costs CA certificates, timezones, `/etc/passwd` and a shell; `alpine` buys a shell and a package manager you may not want in production.
- Multi-stage build, dependencies downloaded before source is copied, `CGO_ENABLED=0`, `-trimpath`, a non-root user, and exec-form `ENTRYPOINT` so signals reach the process.

## Further reading

- [`go` command documentation — build flags, `-trimpath`, `-buildvcs`, and `GOFLAGS`](https://pkg.go.dev/cmd/go#hdr-Compile_packages_and_dependencies) — Go team (docs). The precise semantics of every flag used here.
- [`runtime/debug.ReadBuildInfo` and `go version -m`](https://pkg.go.dev/runtime/debug#ReadBuildInfo) — Go team (docs). What is embedded, what is not, and the `BuildSetting` keys worth reading at startup.
- [Distroless container images](https://github.com/GoogleContainerTools/distroless) — GoogleContainerTools (docs). What each variant contains, which is the information the image-size table above does not give you.
- [`ko`](https://ko.build/) (docs). Building reproducible container images for Go without a Dockerfile, including digest-pinned bases — the tool to reach for when image reproducibility becomes the requirement.
