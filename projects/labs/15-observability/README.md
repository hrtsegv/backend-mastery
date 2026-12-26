# Module 15 labs

Go programs on observability. Three use real servers, one is a small shop with incidents to
search for, and the others need nothing but Go.

From `projects/labs/`:

| Command | Chapter | Uses | Time |
|---|---|---|---|
| `go run ./15-observability/widelab` | 1: one fault in a million requests, with labels and with events | nothing (simulation) | 5 s |
| `go run ./15-observability/sloglab` | 2: a reader that hangs, sampling, sizes, secrets | nothing | 10 s |
| `go run ./15-observability/countlab` | 3: four correct counters and four wrong numbers | Prometheus | 45 s |
| `go run ./15-observability/cardlab` | 3: what a label costs, and what a limit does | Prometheus, **up to 1 GB** | 60 s |
| `go run ./15-observability/histlab` | 4: four distributions, three histograms, the noise of a p99 | nothing (calculation) | 5 s |
| `go run ./15-observability/tracelab` | 5: six ways to break a trace, and the critical path | nothing | 3 s |
| `go run ./15-observability/samplelab` | 6: six strategies for 300,000 traces | nothing (simulation) | 2 s |
| `go run ./15-observability/otellab` | 7: four silent losses in the SDK | nothing | 25 s |
| `go test ./15-observability/otellab` | 7: how to test instrumentation | nothing | 1 s |
| `go run ./15-observability/burnlab` | 8: six alert rules against six months | nothing (simulation) | 1 s |
| `go run ./15-observability/shoplab -incident 1` | 9: a shop with incidents 1 to 4 | all four servers | 3 min, or `-for 60s` |
| `go run ./15-observability/flightlab` | 9: flight recorder, and a CPU profile with labels | nothing | 15 s |
| `go run ./15-observability/costlab` | 10: bytes per span and sample, and the bill | nothing (calculation) | 2 s |
| `go run ./15-observability/trainlab` | 12: the incident of the checkpoint, with repairs | nothing | 45 s |

**Spoilers:** `shoplab/incidents.go` gives the four incidents away, and `trainlab` the solution of
the checkpoint. Look at them afterwards.

```bash
go vet ./15-observability/...
go test -race ./15-observability/...
```

## Servers

```bash
cd 15-observability
docker compose up -d --wait
docker compose down -v          # at the end. Deletes the data
```

| | Address |
|---|---|
| Grafana, dashboard "Shop" | http://127.0.0.1:53000/d/shop |
| Jaeger | http://127.0.0.1:56686 |
| Prometheus | http://127.0.0.1:59090 |
| Collector: spans in, its own metrics | 127.0.0.1:54317, http://127.0.0.1:58888/metrics |

All ports are only reachable from this computer. Nobody has to log in. The containers use the
network of the host, so that Prometheus can reach the programs of the labs. On macOS and Windows,
"host networking" must be switched on in Docker Desktop.

- **Memory:** about 700 MB for all four, and up to 1 GB for Prometheus during `cardlab`.
- **Tail sampling:** `COLLECTOR_CONFIG=collector-tail.yaml docker compose up -d --wait` starts the
  Collector with a different configuration. Without the variable, it keeps everything.
- **Alert rules** are in `stack/rules.yaml`, and their tests run without a server:

  ```bash
  docker run --rm -v ./stack:/rules --entrypoint promtool prom/prometheus:v3.17.0 test rules /rules/rules_test.yaml
  ```

## Notes

- `stack/rules.yaml` contains one rule that is wrong on purpose (`FLAWED`). `countlab` needs it.
- Prometheus scrapes every second here, instead of every 15 to 60. So the windows are short too.
  The mechanisms are the same, and the absolute numbers aren't.
- `shoplab` and `flightlab` write to a new directory in `/tmp`, and print its name.
- In Grafana, a point in the chart "How long do they wait?" is an exemplar. The click opens Jaeger
  directly: Grafana 13.4 still asks Jaeger for an interface that Jaeger 2.23 no longer has.
- The numbers in the chapters were measured on 2026-12-26 with Go 1.26.6 on Ubuntu 24.04 (Linux
  6.8.0-155), a Ryzen 7 5800U on battery, with everything on one computer.
