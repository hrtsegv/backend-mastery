---
title: "Your SSD's bandwidth is not your database's throughput"
description: "Derive storage limits from request size, queue depth, locality and write amplification, and distinguish cached measurements from device measurements."
---

# Your SSD's bandwidth is not your database's throughput

An engine on a device advertised at several GB/s cannot commit 2,000 small writes per second. Replacing the device barely helps. The application is waiting for one durability barrier after every 200-byte update; the advertised number describes a different workload.

This chapter turns a device specification into a workload budget. Build on [Little's Law](../01-engineering-foundations/04-littles-law-and-queues.md) and the [OS write path](../02-operating-systems/07-page-cache-and-the-write-path.md); the new question is which requests the storage engine makes the device perform.

:::tip[Predict first]
1. A hypothetical device completes a 4 KiB read in 100 µs. Can one synchronous reader achieve 100,000 reads/s?
2. An engine ingests 10 MB/s, writes each byte six times, and shares a device with 100 MB/s of compaction reads. Is a 100 MB/s write limit sufficient?
3. If sequential and random reads of a newly written 64 MiB file both exceed 1 GB/s, have you measured the NVMe device?
:::

## Four budgets, not one speed

**[Approximation]** For a workload with average outstanding I/O count `Q`, average completion time `L`, operation size `B`, device operation ceiling `I`, and bandwidth ceiling `D`:

```text
operations/s <= min(Q / L, I, D / B)
```

This is a useful upper-bound model, not a latency prediction. At saturation, queueing increases `L`; plugging idle latency into the equation at every queue depth is circular reasoning.

For the hypothetical 100 µs read, `Q=1` yields at most 10,000 operations/s, or about 39 MiB/s at 4 KiB. Reaching 100,000 operations/s requires about ten requests outstanding if latency stays at 100 µs. A single `ReadAt` loop does not provide that queue depth. Ten goroutines may, but first check whether they hit the device or the page cache.

Use consistent units. `4 KiB × 100,000/s = 409.6 MB/s`, about 390.6 MiB/s. A capacity sheet that mixes MB and MiB is already hiding assumptions.

| Budget | Engine mechanism that spends it | Evidence to collect |
|---|---|---|
| Operations/s | Point reads, small writes, metadata lookups | I/O size distribution and operations/s |
| Bandwidth | Flushes, scans, compaction, backups | Read/write bytes per second separately |
| Latency | Read dependencies and commit barriers | Caller latency, queue depth, sync latency |
| Capacity/endurance | Old versions, temporary outputs, device relocation | Live bytes, allocated bytes, host/device write counts |

CPU and memory are additional constraints: checksums, comparison, decompression and copying can exhaust a core before the device is busy.

## What real devices do

The two device families differ most on small random reads:

| | 7,200 rpm disk (Seagate Exos X18) | Laptop NVMe SSD (WDC SN530, measured below) |
|---|---|---|
| Large sequential reads | 270 MB/s | 1,900–2,500 MB/s |
| Random 4 KiB reads, one at a time | ~80/s | ~12,000/s |
| Random 4 KiB reads, many at once | 170/s at queue depth 16 | ~300,000/s at queue depth 64 |
| What serves requests in parallel | Nothing: one arm, so the drive only reorders requests | Many flash dies behind one controller |

The disk figures come from the [Exos X18 datasheet](https://www.seagate.com/www-content/datasheets/pdfs/exos-x18-channel-DS2045-4-2106US-en_US.pdf), except the ~80/s. **[Approximation]** That one is derived: at 7,200 rpm the wanted sector is half a rotation away on average (4.16 ms), and moving the arm takes roughly another 8 ms, so one read takes about 12 ms.

For the disk, random 4 KiB reads deliver 170 × 4 KiB ≈ 0.7 MB/s against 270 MB/s sequential, a gap of almost 400×. That gap is why storage engines were designed around sequential I/O in the first place. For the SSD, the gap depends on how you ask. From `projects/labs/`:

```bash
go run ./07-storage-engines/devlab -dir /tmp
```

`devlab` writes a disposable 1 GiB file and reads it with `O_DIRECT`, so every read goes to the drive. Go 1.26.6, Linux 6.8.0-155, ext4 on a WDC PC SN530 512 GB:

```text
pattern        size  queue    reads/s      MB/s       p50       p99
random           4K      1      12132      49.7      84µs     110µs
random           4K      4      48010     196.7      81µs     128µs
random           4K     16     164975     675.7      86µs     193µs
random           4K     64     298591    1223.0     184µs     602µs
sequential       4K      1      36256     148.5      24µs      42µs
sequential    1024K      1       1806    1893.7     548µs     611µs
sequential    1024K      4       2354    2468.6   1.681ms   1.871ms
```

**[Implementation detail — this drive; a second run agreed within about 10%]** Three things to take from it:

1. **`Q / L` works until the device saturates.** One read at a time gives 1 / 84 µs ≈ 11,900/s, and the measurement is 12,132. Four give 4 / 81 µs ≈ 49,400, and the measurement is 48,010. From 1 to 16, throughput grows 14× while latency barely moves, because the reads land on different dies. From 16 to 64 it grows only 1.8×, and p99 triples. That is the queue forming.
2. **A single reader sees 4% of the drive.** 49.7 MB/s and 1,223 MB/s are the same drive, file and request size. If your engine does one read, waits, and does the next, a faster SSD barely helps; issuing reads in parallel does.
3. **Request size is the other lever.** At queue depth 1, 1 MiB reads move 38× more bytes per second than random 4 KiB reads. This is why flushes, scans and compaction use large requests.

Now the opening makes sense. 2,000 updates of 200 bytes is 0.4 MB/s, which is nothing for this drive. But each update waits for its own flush. At about 1.2 ms per sync ([Chapter 3](./03-write-ahead-log.md) has the measurement), one writer that waits every time gets about 800 commits per second, whatever the bandwidth column says.

## Why locality survives the move from disks to flash

**[Approximation]** A magnetic disk pays mechanical positioning costs that sequential streams amortize. Flash eliminates the seek, but not the difference between a large transfer and thousands of small dependent requests. Protocol overhead, controller scheduling and host CPU still matter.

**[Implementation detail — NAND-based SSDs]** NAND is programmed in pages and erased in larger blocks. The flash translation layer maps logical addresses to physical locations. Updating a logical block can require writing elsewhere; reclaiming an erase block may copy still-live pages before erasing it. So overwriting a logical block does not overwrite anything physically: the old copy stays on the flash as garbage until its whole erase block is reclaimed. This mechanism and its management costs are described in [Western Digital's Flash 101](https://documents.westerndigital.com/content/dam/doc-library/en_us/assets/public/western-digital/collateral/white-paper/white-paper-sandisk-flash101-management.pdf).

How much copying depends on how full the reclaimed blocks are. **[Approximation]** If a fraction `u` of the block is still live, the drive copies `u` to free `1 − u`, so each byte you write costs `1 / (1 − u)` bytes of flash writes:

| Live data in the reclaimed block | Flash writes per byte written |
|---|---|
| 0% (everything in it was deleted together) | 1× |
| 50% | 2× |
| 80% | 5× |
| 90% | 10× |

This explains two common rules. A nearly full SSD writes slowly, because every block it reclaims is mostly live. And engines that write large files and delete them whole, as LSM-trees do, are kind to flash, because data that was written together tends to die together.

The engineering consequence is a second amplification layer:

```text
application bytes
  -> engine writes (WAL, table flushes, compaction)
  -> filesystem / block-device writes
  -> flash programming and relocation
```

**[Approximation]** If engine amplification is 6× and device amplification is 1.5× over the same interval and compatible byte boundaries, 10 MB/s of application updates corresponds to 90 MB/s of flash programming. Those ratios cannot be multiplied blindly when one includes compression or excludes WAL and the other uses a different interval.

**[Common practice]** Leave capacity and bandwidth headroom for reclamation. “The dataset fits” is insufficient when the next compaction needs old input files and replacement output simultaneously. Hot/cold placement and write locality affect reclamation; sequential writes are useful, not a universal promise of low device amplification.

## A cached experiment that must not become a device claim

From `projects/labs/`:

```bash
go run ./07-storage-engines/iolab -dir /tmp
```

Measured on 2026-10-14: Ubuntu 24.04, Linux 6.8.0-124, Ryzen 7 5800U, Go 1.26.6, ext4 on `/dev/nvme0n1p2`. The program writes and syncs a disposable 64 MiB file, then reads each 4 KiB page once, sequentially and in a seeded random order. Relevant output:

```text
cached random=false  1320.9 MiB/s checksum=2092323
cached random=true   1225.5 MiB/s checksum=2092323
```

**[Implementation detail — this experiment]** The working set was just written and remains cache-friendly. Similar rates here say little about uncached random-read performance. `devlab` shows how little: the same one-at-a-time random reads ran at 1,225 MiB/s from the cache and at 50 MB/s from the drive, about 26× slower. The checksum prevents the read result from being entirely unused; it is not a storage-integrity check.

Change the working-set size and collect `iostat -xz 1` alongside the run if available. Predict what device read bytes should look like before interpreting throughput. Do not drop the machine's global caches to make a teaching graph look cleaner. A controlled device experiment needs a dedicated workload, a declared cache regime, sufficient duration, and system-level I/O evidence.

For a fair comparison, hold operation size, durability, data entropy, concurrency and working set constant. A warm 4 KiB point-read benchmark and a cold 1 MiB scan answer different questions. Cloud volumes add provisioned IOPS, bandwidth, network and burst limits; use the selected volume's contract rather than extrapolating local NVMe results.

## What breaks this design?

Consider an engine designed for 20 MB/s of ingress. Its WAL adds 20 MB/s and table flushes plus compaction add 180 MB/s. It also needs 160 MB/s of compaction reads. A device sustaining 250 MB/s of mixed traffic is inadequate even if its isolated write benchmark exceeds 200 MB/s.

At 10× ingress, the first remedy may be reducing rewritten bytes, batching barriers, or moving a scan off the critical device. At 100×, partitioning changes the budget only if the partitions distribute the hot keys and storage traffic. More frontends do not increase one device's durable commit rate.

Treat batching as a **trade-off**: it amortizes expensive operations while adding waiting time and a larger failure group. Treat direct I/O as an **implementation choice**: it moves cache responsibility into the engine, rather than making storage inherently fast.

## Exercises

1. **Estimation.** For a hypothetical 500 MB/s, 80,000 IOPS device, calculate the throughput ceilings at 1, 4 and 64 KiB. Add a 200 µs latency assumption and queue depths 1 and 16. Which ceiling binds in each case?
2. **Performance.** Run the lab three times. Record the filesystem, working set, CPU regime and device traffic. Explain a result you cannot attribute to the device.
3. **Design.** Budget a 50 MB/s ingestion service with 8× engine write amplification and 6× compaction-read amplification. Reserve 30% of measured mixed-I/O capacity. How much capacity is required?
4. **Reflection.** Name the observation that would make you buy a faster device, and the observation that would make you redesign the engine instead.

## Common misconceptions

- **"Random I/O is free on an SSD."** Only with many requests in flight. One at a time, random 4 KiB reads used 2% of this drive's sequential bandwidth.
- **"A drive with more IOPS will speed up my reader."** Not if the reader issues one request at a time. Its limit is `1 / latency`.
- **"My file read ran at 1 GB/s, so the drive does 1 GB/s."** It probably came from the page cache. Check the device's own read counters.
- **"An SSD overwrites data in place."** It writes elsewhere and reclaims later. The copying in between is write amplification you never see in your own metrics.

## Interview perspective

A strong answer to “how many writes can this SSD handle?” first asks about size, durability, locality, concurrency and background work, then computes a bound. A weak answer quotes a bandwidth number. Be ready to explain why a cached benchmark can be useful while being irrelevant to the device question.

## Solution to the prediction

1. **No.** One synchronous reader has one request outstanding, so it can do at most 1 / 100 µs = **10,000 reads/s**. Reaching 100,000 needs about ten in flight, and a device that can serve ten at once.
2. **You cannot tell from a write limit alone.** The writes are 10 × 6 = 60 MB/s, which fits under 100. But the device also serves 100 MB/s of compaction reads, so the total is **160 MB/s of mixed traffic**. You need the device's capacity for that mix.
3. **No.** The file was just written, so its pages are still in memory. You measured the page cache. The `devlab` table shows what the drive does with the same request pattern.

## Summary

The engine converts a logical workload into a physical one. Budget operations, bandwidth, latency, capacity and CPU at declared boundaries. Throughput is outstanding requests divided by latency until the device saturates, so parallelism and request size decide how much of a drive you can use. A benchmark is evidence only for the workload and cache regime it actually exercised.

## Further reading

- [Flash 101 and Flash Management](https://documents.westerndigital.com/content/dam/doc-library/en_us/assets/public/western-digital/collateral/white-paper/white-paper-sandisk-flash101-management.pdf) — Western Digital (type: docs). Physical programming, erasure and management beneath logical block addresses.
- [Why latency in mainstream data center SSDs matters](https://my.micron.com/about/blog/applications/data-center/why-latency-in-data-center-ssds-matters-and-how-micron-became-best-in-class) — Micron (type: blog). How reads compete with program, erase and reclamation work; product figures are not portable constants.
