---
title: "The page cache and the write path"
description: What happens between write() and the disk — dirty pages, writeback, fsync and what it flushes, O_DIRECT and O_SYNC, readahead, mmap — with the latency of each regime measured, and why "written" has three meanings.
---

# The page cache and the write path

A queue service acknowledges each message after `write()` returns, at 200,000 messages a second. A power failure loses the last thirty seconds of acknowledged messages. The engineer adds `fsync` after every write; throughput drops to 700 messages a second. Then someone suggests `O_DIRECT` to "bypass the cache and write straight to disk"; throughput recovers and the next power failure loses data again — because the disk has a cache too.

Between your `write` call and the magnetic or flash medium sit at least four buffers, each with its own semantics for what "written" means, and each with a syscall or flag that controls it. The **page cache** is the largest and most important: it is where the kernel keeps file data in memory, where reads are served from when they hit, where writes go before the disk sees them, and — as Chapter 10 will show — what a container's memory limit counts. This chapter measures every stage of the write path so that when a chapter in Module 07 says "the WAL must be fsynced before acknowledging", you know what that costs and what it does not buy.

:::tip[Predict first]
A program writes 4 KiB to a file and the call returns. Where are the bytes? Roughly how long did the call take — 1 µs, 100 µs, 1 ms? Now it calls `fsync`: how long, and where are the bytes now? Now it opens the file with `O_DIRECT` and writes 4 KiB: how long, and are the bytes durable? Write down three latencies and three locations.
:::

## The page cache

The page cache is the kernel's cache of file contents, held in physical pages that are indexed by (file, offset). Nearly all file I/O goes through it:

- **`read(2)`** copies from the page cache into your buffer if the pages are present (a **hit**); otherwise it issues disk I/O to fill them (a **miss**), blocking the calling thread until the data arrives, then copies. Sequential reads trigger **readahead**: the kernel notices the pattern and reads the next chunk (128 KiB by default, growing adaptively) before you ask, so a streaming read pays the disk latency once and then finds each subsequent read already cached.
- **`write(2)`** copies from your buffer into page-cache pages, marks them **dirty**, and returns. That is all it does. The disk is not involved.
- Free memory is used as page cache opportunistically — `free`'s `buff/cache` column, and the reason "used memory" on a healthy host is always near the total. Cache pages are dropped instantly under pressure if clean, and written back first if dirty.

Measured, from `coldwarm`: a 1 GiB file written and fsynced, then evicted from the cache with `posix_fadvise(DONTNEED)`, then read three times. `mincore(2)` reports how many of the file's pages are resident at each point:

```
wrote and fsynced 1024 MiB; resident: 100% (262144 of 262144 pages)
after fadvise(DONTNEED);  resident:   0% (0 of 262144 pages)
cold read          2433 MB/s  (441ms)   resident: 100% (262144 of 262144 pages)
warm read          5207 MB/s  (206ms)   resident: 100% (262144 of 262144 pages)
warm read again    5291 MB/s  (203ms)   resident: 100% (262144 of 262144 pages)
```

After writing, the whole file is resident: writing *populates* the cache. After `DONTNEED`, none of it is — the same hint a streaming program uses to avoid polluting the cache with a file it will not read again. The cold read (2.4 GB/s here — the lab VM's disk image sits on the host's NVMe, and the host has a cache of its own; a physical NVMe drive gives 2–7 GB/s sequentially, a cloud volume perhaps 250 MB/s) fills the cache; the warm reads are memory-copy speed, 5.2 GB/s, limited by one core copying. On a slow disk the ratio is not 2× but 50×, and it is the entire reason databases fit their working set in memory.

## The write path

```mermaid
flowchart LR
  U[user buffer] -->|"write(2): memcpy, ~1–4 µs"| PC[page cache<br/>dirty pages]
  PC -->|"writeback: background,<br/>or fsync/fdatasync/O_SYNC"| BL[block layer<br/>I/O scheduler, request queue]
  BL -->|"submit to device"| DC[drive write cache<br/>volatile DRAM on the drive]
  DC -->|"FLUSH / FUA"| M[medium<br/>flash or platter]
  U -.->|"O_DIRECT: DMA, bypasses page cache,<br/>lands in drive cache"| DC
```

Each arrow is a buffer boundary with its own trigger:

**User buffer → page cache: `write(2)`.** A memory copy plus dirty-page bookkeeping. Measured at 4.2 µs per 4 KiB in the lab (and ~1 µs per 70-byte line in Chapter 4). Nothing has left the process's machine; nothing survives a power failure or a kernel panic. It survives a *process* crash, because the pages belong to the kernel — which is why a crashed program's last log lines usually do make it to disk eventually, and why "the process crashed and the file is intact" is not evidence of durability.

**Page cache → block layer: writeback.** Dirty pages are written to the device by kernel flusher threads on a schedule: pages older than `vm.dirty_expire_centisecs` (30 s) are written when the flusher runs (every `vm.dirty_writeback_centisecs`, 5 s); when dirty pages exceed `vm.dirty_background_ratio` (10% of memory) writeback starts in the background; when they exceed `vm.dirty_ratio` (20%), **the writing process itself is throttled** — its `write` calls block until enough has been written back. That last rule is why a bulk writer suddenly stalls: it has out-run the disk and the kernel has made it wait. `/proc/meminfo`'s `Dirty` and `Writeback` lines show the state; `vmstat`'s `bo` column shows the flow. Or writeback happens *now*, because you asked: `fsync`, `fdatasync`, `sync_file_range`, `msync`, or the `O_SYNC` flag.

**Block layer → device.** Requests are merged and sorted by the I/O scheduler (`none` or `mq-deadline` for NVMe/SSD, `bfq` for desktops), queued to the device's hardware queues, and completed by interrupt. `iostat -xz` (Chapter 11) shows this layer: requests per second, merge rates, queue depth, and `await`.

**Device cache → medium: FLUSH.** Drives have their own volatile write cache — tens to hundreds of megabytes of DRAM on the drive — and acknowledge writes when data reaches it. A power loss empties it. The kernel asks the drive to commit its cache to the medium with a **cache flush** command, and can mark individual writes **FUA** (force unit access) to bypass the cache. `fsync` issues the flush; `O_DIRECT` alone does not.

That last sentence is the opening story. Here is the whole path measured, 200 writes of 4 KiB in each regime, on the container's overlay filesystem (ext4 underneath, a virtual disk backed by NVMe):

```
dir=/tmp  (200 × 4 KiB writes per regime)
write only (page cache)          4.2 µs/op   worst 48µs
write + fdatasync             1413.2 µs/op   worst 3.866ms
write + fsync                 1575.6 µs/op   worst 3.669ms
O_DIRECT write                 216.4 µs/op   worst 886µs
O_DIRECT write + fsync        1499.6 µs/op   worst 6.666ms
O_SYNC write                   1490.7 µs/op   worst 3.422ms
```

Four rungs, three orders of magnitude:

- **`write` alone: 4 µs.** The bytes are in the page cache. Not durable.
- **`O_DIRECT` alone: 216 µs.** The bytes bypassed the page cache and went to the *drive's cache* by DMA — the cost of a device round trip without a flush. Not durable: a power cut loses them. This is the trap in the opening story, and the 7× between this line and the next is the drive's volatile cache.
- **`fdatasync` / `fsync` / `O_SYNC` / `O_DIRECT + fsync`: ~1.4–1.6 ms.** The bytes are on the medium — as far as the drive is honest about its flush (Module 07 discusses drives that lie). The cost is the same in every variant because the expensive part is the same: the flush. `fdatasync` is slightly cheaper than `fsync` because it skips metadata that does not affect reading the data back (the modification time); on a file whose size is changing, both must journal the size.

So a single writer doing one durable write at a time gets **~700 per second** on this hardware, the number from Module 01's ladder, and the reason every database batches many commits into one flush (group commit, Module 07). And on a memory filesystem the whole ladder collapses, because there is nothing to flush to:

```
dir=/scratch (tmpfs)
write + fsync                    2.6 µs/op
O_DIRECT write + fsync           2.3 µs/op
```

`fsync` on tmpfs is a no-op that succeeds. "Durable" on tmpfs means "in RAM". A service that keeps its state on an ephemeral filesystem — a container's writable layer on some hosts, `/dev/shm`, a Kubernetes `emptyDir` with `medium: Memory` — can call `fsync` all day and lose everything on reboot. Know what is under the path.

While the writes were running, the thread's wait channel gave away the mechanism: `cat /proc/<pid>/wchan` reported **`jbd2_log_wait_commit`** — the thread was waiting for ext4's journal to commit, which is what `fsync` on ext4 does — and `iostat` showed **1,246 flushes per second** (`f/s`) alongside the writes. The flush is a visible, countable device operation.

## fsync's fine print

`fsync(fd)` promises that the file's data *and metadata* — its size, its block mapping — are durable when it returns. It does not promise that the file's **directory entry** is. Creating a file, or renaming one over another, changes the *directory*, which is a separate object with its own dirty pages. After a crash, a file that was written and fsynced can exist with its contents intact but be missing from its directory, or the rename that was meant to atomically replace `config.json` (Chapter 8) can be un-done. The rule that database engines follow: **after creating or renaming a file whose existence matters, `fsync` the directory too.** (ext4 has heuristics that make some common patterns safe without it — **[Implementation detail]**, and one the "all filesystems are not created equal" study in Chapter 8 found to be filesystem-specific.)

Second fine print: **`fsync` can fail**, and what happens to the dirty pages afterwards has historically been unspecified and surprising — on older kernels the pages were marked clean and the error was reported once, so a retry of `fsync` would succeed while the data had never reached disk. This was the cause of a class of PostgreSQL data-loss bugs, and the kernel and PostgreSQL both changed in response. Module 07 covers it; the rule now: treat an `fsync` error as fatal for the file, not as something to retry.

## O_DIRECT, O_SYNC, mmap

**`O_DIRECT`** bypasses the page cache: reads and writes go straight between your buffer and the device by DMA, with alignment requirements (buffer address, file offset, and length aligned to the logical block size — 512 bytes or 4 KiB) that the `writepath` program satisfies by hand. It exists for programs that maintain their own cache and do not want the kernel keeping a second copy — the **double-caching** problem: a database with a 20 GB buffer pool on a machine whose page cache also holds the same 20 GB of file pages has wasted half its memory. InnoDB uses `O_DIRECT`; PostgreSQL deliberately does not (it relies on the page cache and keeps a smaller `shared_buffers`); RocksDB supports both. The cost of `O_DIRECT` is that you lose readahead, lose write coalescing, and must do your own caching well — and, as measured, you do not get durability for free.

**`O_SYNC`** makes every `write` behave as `write + fsync`; `O_DSYNC` as `write + fdatasync`. Same cost, one syscall fewer, less control over batching.

**`mmap`** maps a file's pages into your address space: reads are page faults that fill from the cache (or disk), writes dirty the pages in place, and `msync` is the `fsync` equivalent. It removes the copy between the cache and your buffer and lets the file act like memory, at the cost of page-fault latency you cannot see (a read of an unmapped page blocks the thread, invisibly to the poller, exactly like a file read), unbounded RSS that is really page cache, and complicated error handling (an I/O error becomes `SIGBUS`). Storage engines use it (`bbolt` maps the whole database; LMDB is built on it) and Module 07 weighs the trade-off.

## The page cache and containers

One more property, measured in Chapter 10 but worth stating here because it is where "the container is using 90% of its memory" comes from: **file pages a process reads or writes are charged to its cgroup**, and `memory.current` includes them. A service that streams a 1 GiB file through a 256 MiB container will show `memory.current` at the limit — and not be killed, because the cache is reclaimable and the kernel reclaims it before resorting to the OOM killer. Dashboards that show "memory usage" from `memory.current` (Docker's `docker stats` does) are showing cache; the number that predicts an OOM kill is anonymous memory, `anon` in `memory.stat`, or the "working set" that subtracts inactive file pages.

## Experiment

The claim under test: *write goes to the cache; fsync goes to the medium and costs ~1 ms; O_DIRECT goes to the drive cache and costs ~200 µs; tmpfs makes fsync free; eviction and residency are observable.*

```bash
go run ./02-operating-systems/coldwarm -size-mb 1024 -path /tmp/cold.bin
go run ./02-operating-systems/writepath -dir /tmp
go run ./02-operating-systems/writepath -dir /scratch          # container started with --tmpfs /scratch
grep -E 'Dirty|Writeback' /proc/meminfo                        # before, during, and after a large write
```

Predict, then change:

1. In `writepath`, use 64 KiB writes instead of 4 KiB. Which regimes get proportionally more expensive and which barely change? What does that say about where the fixed cost is?
2. Write 512 MiB with plain `write` and watch `Dirty` in `/proc/meminfo` every 100 ms from another shell, then call `fsync` and watch `Writeback`. How long does the kernel take to write it back on its own if you do not?
3. Read `coldwarm`'s file with a 4 KiB buffer at random offsets instead of sequentially, cold. What happened to readahead, and to the throughput? Now add `unix.Fadvise(..., FADV_RANDOM)`; then `FADV_WILLNEED` on the whole file before reading.
4. Run `writepath -dir` on two different places: your home directory and `/dev/shm`. On Windows or macOS, also run it on a directory that Docker mounts from the host. For each, name the filesystem (`findmnt -T <dir>`) and say whether you would trust the number, and why.

## Exercises

1. **Estimation.** A service must durably persist 20,000 events per second on a disk where `fdatasync` costs 1.4 ms. How many disks does one-fsync-per-event need? With group commit batching events for 5 ms, how many fsyncs per second, and what latency does an event pay? What changes on a cloud volume with 3 ms fsync?
2. **Debugging.** A service that writes logs unbuffered at 50 MB/s starts stalling for hundreds of milliseconds every few seconds; CPU is low. Name the mechanism, the two sysctls involved, the `/proc/meminfo` evidence, and two fixes.
3. **Design.** You are writing a write-ahead log (Module 07 will have you build it). Decide, with the numbers from this chapter, between `write`+`fdatasync` per record, `O_DSYNC`, and `O_DIRECT`+`fdatasync`; state what each buys and costs, and what the directory-fsync rule means for log segment rotation.
4. **Reasoning.** `O_DIRECT` skipped the page cache and still needed `fsync` to be durable. Draw the write path with each buffer and mark which flag or call empties which buffer. Where would a drive that ignores flush commands break the picture?
5. **Reading.** In `os/file_posix.go` and `internal/poll/fd_fsync_*.go`, find what `(*os.File).Sync` calls on Linux and on macOS. Why does macOS need something other than `fsync` for durability (`F_FULLFSYNC`)?

## Common misconceptions

- **"`write` returned, so it is on disk."** It is in the page cache. It survives a process crash, not a power loss or kernel panic.
- **"`O_DIRECT` writes go straight to the platter/flash."** They go to the drive's cache. A flush is still required for durability; measured as 216 µs vs. 1.5 ms.
- **"`fsync` is slow because of the filesystem."** It is slow because of the device flush (~1 ms on consumer flash, ~100 µs on enterprise drives with power-loss protection, 1–5 ms on cloud volumes). The filesystem's journal adds a little.
- **"Free memory is wasted memory; the page cache is using all my RAM."** The page cache *is* free memory, in use until needed. Watch `available`, not `free`.
- **"Renaming over a file is durable once the rename returns."** The directory change is in the cache like everything else; fsync the directory if you need it to survive a crash.

## Interview perspective

"What does `fsync` actually guarantee?" is asked at storage- and database-heavy companies; the strong answer walks the four buffers and names what each call empties, gives the ~1 ms cost and the ~700/s ceiling, and knows the directory rule and that `O_DIRECT` is not durability. "Why is my write throughput 700/s?" wants group commit as the answer. Weak answers treat `fsync` as "flush to disk" without knowing which disk cache.

## Solution to the prediction

After `write`: the bytes are in the **page cache**, ~**4 µs**. After `fsync`: on the **medium**, ~**1.5 ms** on this hardware (0.1–5 ms across devices). With `O_DIRECT` alone: in the **drive's volatile cache**, ~**200 µs**, and **not durable** — the flush that `fsync` would issue has not happened.

## Summary

- The page cache holds file pages; reads hit it or block on disk; writes dirty it and return in microseconds; writeback happens on a schedule, under pressure, or on request.
- Four buffers: user, page cache, drive cache, medium; `write` fills the first two, `O_DIRECT` skips the second, `fsync`/`fdatasync`/`O_SYNC` empty through to the medium with a device flush (~1 ms).
- One durable write at a time yields ~700/s; group commit is how databases do better; tmpfs makes `fsync` a no-op.
- `fsync` covers data and metadata, not the directory entry; fsync directories after create/rename; treat `fsync` errors as fatal.
- File pages are charged to the cgroup and reclaimed before an OOM kill; "memory usage" including cache is not the number that predicts a kill.

## Further reading

- [`fsync(2)`](https://man7.org/linux/man-pages/man2/fsync.2.html), [`open(2)`](https://man7.org/linux/man-pages/man2/open.2.html) (the `O_DIRECT` and `O_SYNC` notes), [`posix_fadvise(2)`](https://man7.org/linux/man-pages/man2/posix_fadvise.2.html), [`mincore(2)`](https://man7.org/linux/man-pages/man2/mincore.2.html) — Linux manual pages (docs). The exact guarantees, the alignment rules, and the hints.
- [Ensuring data reaches disk](https://lwn.net/Articles/457667/) — Jeff Moyer, LWN (article, 2011). The four-buffer model, drive caches, `FUA`, and the directory-fsync rule in one careful piece; the best single read on this chapter's subject.
- [PostgreSQL's fsync() surprise](https://lwn.net/Articles/752063/) — LWN (article, 2018), and the PostgreSQL wiki page "Fsync Errors". What happens when `fsync` fails, why it lost data, and what changed in the kernel and the database; Module 07 returns to it.
