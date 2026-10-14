---
title: "Your SSD's bandwidth is not your database's throughput"
description: "Derive storage limits from request size, queue depth, locality and write amplification, and distinguish cached measurements from device measurements."
---

# Your SSD's bandwidth is not your database's throughput

An engine on a device advertised at several GB/s cannot commit 2,000 small writes per second. Replacing the device barely helps. The application is waiting for one durability barrier after every 200-byte update; the advertised number describes a different workload.

This chapter turns a device specification into a workload budget. Build on [Little's Law](../01-engineering-foundations/04-littles-law-and-queues.md) and the [OS write path](../02-operating-systems/07-page-cache-and-the-write-path.md); the new question is which requests the storage engine makes the device perform.

## Predict first

Write answers in `notes/`:

1. A hypothetical device completes a 4 KiB read in 100 µs. Can one synchronous reader achieve 100,000 reads/s?
2. An engine ingests 10 MB/s, writes each byte six times, and shares a device with 100 MB/s of compaction reads. Is a 100 MB/s write limit sufficient?
3. If sequential and random reads of a newly written 64 MiB file both exceed 1 GB/s, have you measured the NVMe device?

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

## Why locality survives the move from disks to flash

**[Approximation]** A magnetic disk pays mechanical positioning costs that sequential streams amortize. Flash eliminates the seek, but not the difference between a large transfer and thousands of small dependent requests. Protocol overhead, controller scheduling and host CPU still matter.

**[Implementation detail — NAND-based SSDs]** NAND is programmed in pages and erased in larger blocks. The flash translation layer maps logical addresses to physical locations. Updating a logical block can require writing elsewhere; reclaiming an erase block may copy still-live pages before erasing it. Thus a logical overwrite is not necessarily a physical overwrite. This mechanism and its management costs are described in [Western Digital's Flash 101](https://documents.westerndigital.com/content/dam/doc-library/en_us/assets/public/western-digital/collateral/white-paper/white-paper-sandisk-flash101-management.pdf).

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

**[Implementation detail — this experiment]** The working set was just written and remains cache-friendly. Similar rates here say little about uncached random-read performance. The checksum prevents the read result from being entirely unused; it is not a storage-integrity check.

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

## Interview perspective

A strong answer to “how many writes can this SSD handle?” first asks about size, durability, locality, concurrency and background work, then computes a bound. A weak answer quotes a bandwidth number. Be ready to explain why a cached benchmark can be useful while being irrelevant to the device question.

## Summary

The engine converts a logical workload into a physical one. Budget operations, bandwidth, latency, capacity and CPU at declared boundaries. A benchmark is evidence only for the workload and cache regime it actually exercised.

## Further reading

- [Flash 101 and Flash Management](https://documents.westerndigital.com/content/dam/doc-library/en_us/assets/public/western-digital/collateral/white-paper/white-paper-sandisk-flash101-management.pdf) — Western Digital (type: docs). Physical programming, erasure and management beneath logical block addresses.
- [Why latency in mainstream data center SSDs matters](https://my.micron.com/about/blog/applications/data-center/why-latency-in-data-center-ssds-matters-and-how-micron-became-best-in-class) — Micron (type: blog). How reads compete with program, erase and reclamation work; product figures are not portable constants.
