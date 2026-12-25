# Module 07 labs

Run from `projects/labs/` with the effective workspace Go 1.26.6 toolchain:

```bash
go run ./07-storage-engines/devlab -dir /tmp      # Linux; writes 1 GiB, about 25 s
go run ./07-storage-engines/iolab -dir /tmp
go run ./07-storage-engines/crashlab
go run ./07-storage-engines/wallab
go run ./07-storage-engines/indexlab
go run ./07-storage-engines/bboltlab -dir /tmp    # writes a ~300 MB database
go run ./07-storage-engines/bloomlab
go run ./07-storage-engines/amplab
go run ./07-storage-engines/versionlab
go run ./07-storage-engines/encodinglab
go test -race -count=1 ./07-storage-engines/...
go vet ./07-storage-engines/...
go test ./07-storage-engines/wallab -run '^$' -fuzz FuzzScan -fuzztime=10s -parallel=4
```

`devlab`, `iolab` and `bboltlab` create and remove disposable files; choose the
directory intentionally. `devlab` needs a filesystem that supports `O_DIRECT`
(ext4 and XFS do; tmpfs may not) and measures the device. `bboltlab` counts
pages in a real bbolt v1.4.3 database; its page counts repeat exactly and its
timings do not. Both were recorded on 2026-12-25 with Go 1.26.6 on Linux
6.8.0-155, ext4 on a WDC PC SN530.

The recorded `/tmp` run used ext4 on `/dev/nvme0n1p2`, Ubuntu 24.04,
Linux 6.8.0-124, Ryzen 7 5800U, Go 1.26.6, on 2026-10-14. Cached-read
throughput is not raw device throughput. Sync-batching timings do not include
real caller queueing or prove power-loss survival.

`encodinglab` measures real byte counts and one illustrative codec timing per
layout on deterministic correlated data. Other labs count logical work or
exercise explicit models/codecs: apart from `bboltlab` they do not measure
B-tree/LSM implementations, and none emulate every Linux crash behavior. `crashlab` permits unsynced new content
to be empty/complete and namespace state to persist independently; partial
blocks and hardware faults are outside that small model.

The tests here should pass under `-race`. This differs from the deliberate race
demonstrations in Modules 04–05. WAL codec truncation tests exercise framing,
not an acknowledgment history; arbitrary corruption of durable history is a
separate fault model from interruption of a new append.

See [the module page](../../../docs/07-storage-engines/index.md) for the chapters
and guided projects. Implementations belong in `projects/{wal,minikv,btree}`;
these labs do not replace those learner projects.
