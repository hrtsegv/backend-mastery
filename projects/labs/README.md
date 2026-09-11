# labs

Runnable experiments referenced from the curriculum, one directory per module.
Each experiment is a small `main` package (or a `_test.go` with benchmarks)
that demonstrates a claim from a chapter. They are measurements, not
benchmarks: single runs with fixed iteration counts, meant to be read, run,
modified, and re-run.

```bash
go run ./01-foundations/ladder      # the latency ladder on your hardware
go run ./01-foundations/queuesim    # queueing delay vs. utilization
go run ./01-foundations/tail        # latency distributions and fan-out
go test ./01-foundations/labcheck -run '^$' -bench . -benchmem -count 6
go run -race ./01-foundations/racy  # needs a C toolchain; on Windows, run it in WSL2
```

Your numbers will differ from the ones printed in the chapters. That is the point.
