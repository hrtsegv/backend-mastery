# Module 14 labs

Go programs on messaging. Nine use real servers and measure what they do, also while
clients and brokers are killed. Four are simulations or calculations.

From `projects/labs/`:

| Command | Chapter | Uses | Time |
|---|---|---|---|
| `go run ./14-messaging/asynclab` | 1: calls or a message; how long a backlog lasts | nothing (simulation) | 3 s |
| `go run ./14-messaging/shapelab` | 2: four questions to four brokers | Kafka, NATS, RabbitMQ | 70 s |
| `go run ./14-messaging/loglab` | 3: batches, files, a search, compaction | Kafka | 40 s |
| `go run ./14-messaging/ackslab` | 4: what a confirmation costs, and five ways to kill a leader | Kafka, **kills brokers** | 4 min |
| `go run ./14-messaging/txlab` | 5: lost answers, crashes, transactions and their price | Kafka | 70 s |
| `go run ./14-messaging/grouplab` | 6: when to commit, parallel work, more partitions | Kafka | 75 s |
| `go run ./14-messaging/rebalancelab` | 7: a deployment and a sudden death, with three protocols | Kafka | 50 s |
| `go run ./14-messaging/poisonlab` | 8: five policies for a broken event and a broken database | nothing (simulation) | 1 s |
| `go run ./14-messaging/laglab` | 9: prefetch, and a consumer that was away for too long | RabbitMQ, Kafka | 45 s |
| `go run ./14-messaging/outboxlab` | 10: five ways to read an outbox, and what a slot keeps | PostgreSQL | 45 s |
| `go run ./14-messaging/eslab` | 11: conflicts, snapshots and projections | PostgreSQL | 20 s |
| `go run ./14-messaging/schemalab` | 12: eight changes to an event, in JSON and Protobuf | nothing (calculation) | 1 s |
| `go run ./14-messaging/windowlab` | 13: watermarks, a silent partition, checkpoints | nothing (simulation) | 1 s |

```bash
go vet ./14-messaging/...
```

## Servers

`compose.yaml` starts three Kafka brokers (each is a controller too) on ports 59092 to
59094, NATS on 54222, RabbitMQ on 55672 and PostgreSQL on 55435. They are only reachable
from this computer. Everything together needs about 1.5 GB of memory, Kafka alone about
1.2 GB.

```bash
cd 14-messaging
docker compose up -d --wait               # everything
docker compose up -d --wait k1 k2 k3      # only Kafka
docker compose down -v                    # stop, and delete all lab data
```

## Notes

- **One Kafka lab at a time.** They measure throughput and pauses, and they use the same
  brokers. `ackslab` stops and kills them. If you stop it with Ctrl-C, it starts them again.
  If something is missing all the same, run `docker compose up -d --wait`.
- The brokers have shorter timeouts and more frequent cleaning than by default, so that the
  labs end quickly. The comments in `compose.yaml` name the defaults.
- `internal/lab` contains `MortalClient`: a Kafka client whose connections can be cut
  without a goodbye, like a process that is killed.
- Each broker is a controller too. If you stop two of three, the cluster has no majority for
  decisions, and no partition gets a new leader until one is back.
- Numbers of crashes, repetitions and lost records depend on chance and differ from run to
  run. Zeros don't.

## Recorded environment

2026-12-26: Go 1.26.6, Kafka 4.4.0, NATS 2.15.4, RabbitMQ 4.4.2, PostgreSQL 18.7, with
franz-go 1.22.5, nats.go 1.56.0, amqp091-go 1.17.0, pgx 5.13.0 and protobuf 1.36.11. All
servers in Docker on one machine: Ubuntu 24.04, Linux 6.8.0-155, Ryzen 7 5800U (8 cores,
16 threads), one NVMe disk, **on battery**.
