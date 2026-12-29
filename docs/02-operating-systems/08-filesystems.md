---
title: "Filesystems"
description: Inodes, names, and what a filesystem actually promises — which operations are atomic, what survives a crash, why deleted files keep taking space, and what is under a container's paths.
---

# Filesystems

A service reloads its configuration file whenever it changes. A deploy rewrites the file; one instance in twenty reads it at the wrong moment, gets an empty file, and starts with defaults — which, for a rate limiter, means no limits. Elsewhere, a host's disk is full; `du` finds twenty gigabytes of files on a hundred-gigabyte volume; a process is holding eighty gigabytes of *deleted* log files open. And a team moves a database into a container and finds that writes to "the filesystem" are five times slower than on the host, because the container's filesystem is not a filesystem but a stack of them.

Chapter 7 was about getting bytes to the medium. This chapter is about the *structure* on the medium: what a file is, what a name is, what operations the filesystem promises to do atomically, what it promises to keep after a crash, and what the filesystems you will actually meet — ext4, xfs, tmpfs, overlayfs, and the network filesystems under container mounts — do differently. It is short on internals (Module 07 goes down to pages and B-trees) and long on the guarantees a backend engineer relies on without knowing it.

:::tip[Predict first]
A writer replaces a 256 KiB file's contents by opening it with `O_TRUNC` and writing, in a loop, while a reader reads it as fast as it can. What fraction of the reads see an empty or partial file — under 1%, about 10%, most of them? If the writer instead writes a temp file, fsyncs it, and renames it over the original, what fraction? And: a process creates a 512 MiB file, keeps it open, and deletes it. Is the space free?
:::

## Names and inodes

A filesystem stores **inodes**: fixed-size records holding a file's metadata — type, permissions, owner, size, timestamps, link count — and the map from file offsets to disk blocks (in ext4 and xfs, as **extents**: runs of contiguous blocks). An inode has a number and no name. **Directories** are files whose contents map names to inode numbers. A **hard link** is a second name for the same inode; the link count says how many names exist. The kernel's VFS layer sits above every filesystem with the same objects: superblock (the filesystem), inode, **dentry** (a cached name-to-inode entry), and file (the open description from Chapter 3).

`stat` shows most of this:

```
  File: config.json
  Size: 262144      Blocks: 512        IO Block: 4096   regular file
Device: 8,3    Inode: 1835021     Links: 1
```

`Blocks` is in 512-byte units (so 512 blocks = 256 KiB); `IO Block` is the filesystem's block size, 4 KiB, which is the unit in which data is allocated and written and the reason a 100-byte file occupies 4 KiB. Inodes are a finite resource with their own allocation: `df -i` shows them, and a volume full of tiny files runs out of inodes with plenty of space left.

Three consequences that surprise engineers:

**A name is not a file.** Deleting a name (`unlink`, `rm`) decrements the link count; the inode and its blocks are freed only when the count reaches zero *and no process holds it open*. Measured:

```
before                                   free on /tmp: 971355 MiB
after creating a 512 MiB file            free on /tmp: 970843 MiB
after unlink, file still open            free on /tmp: 970843 MiB
readlink /proc/self/fd/N:                /tmp/unlinkopen.bin (deleted)
after close                              free on /tmp: 971355 MiB
```

The space came back on `close`, not on `rm`. This is the second opening story: a process that never closes (or reopens) its log file keeps every rotated-and-deleted log alive, `du` cannot see them because they have no name, and `df` reports the truth. `ls -l /proc/<pid>/fd` shows them with `(deleted)` appended; `lsof +L1` lists every deleted-but-open file on the host. The fix is on the *writer* — reopen on rotation (the `SIGHUP` convention, Chapter 9) or rotate by copy-and-truncate — never on the deleter.

**Two names, one file.** Hard links share the inode, so a change through one name is visible through the other, and deleting one leaves the other intact. Symbolic links are different: a symlink is a small file containing a path, resolved at every access, which can dangle.

**Renaming is cheap and atomic.** `rename(2)` changes a directory entry; it does not move data. Within one filesystem it is O(1) regardless of file size, and — the property everything below depends on — a name is *never* observed pointing at nothing.

## What is atomic

POSIX promises very little atomicity to a program using a filesystem, and Linux's filesystems deliver a bit more than POSIX promises. What you can rely on:

**`rename(2)` is atomic with respect to other processes** (**[Guaranteed]** by POSIX and Linux): if `new` exists, any process looking up `new` sees either the old inode or the new one, never an absent name and never a partial file. That makes *write temp, then rename over the target* the standard way to replace a file's contents safely. Measured — a writer replacing a 256 KiB file in a loop while a reader reads it continuously:

```
overwrite in place       writes=16119  reads=145615  empty-or-partial reads=143696
temp + fsync + rename    writes=777    reads=23609   empty-or-partial reads=0
```

Overwriting in place (`O_TRUNC` then `write`) left the reader seeing an empty or partial file **98.7% of the time** — `O_TRUNC` empties the file, and the reader's `read` races the writer's. That is the first opening story, and it is not a rare edge case; it is the *normal* case. The rename version produced **zero** bad reads in 23,609. (It also did 20× fewer writes, because each cycle paid the ~1.5 ms `fsync` from Chapter 7; the trade-off is explicit in the numbers.)

**`write(2)` is not atomic across a crash and only weakly atomic across processes.** A single `write` of 16 KiB can be torn at a 4 KiB block boundary — or a 512-byte sector — by a power loss: some blocks new, some old. That is the **torn write**, and it is why storage engines checksum every page and never rely on a multi-block write being all-or-nothing (Module 07). Across concurrent processes, Linux filesystems serialize writers on the inode so two `write` calls do not interleave their bytes (**[Implementation detail]**, ext4 and xfs; POSIX does not promise it for regular files), but a concurrent *reader* may observe a partial write. Pipes are the exception: writes up to `PIPE_BUF` (4,096 bytes on Linux) are atomic, which is what makes many processes writing lines to one pipe safe.

**`O_APPEND` makes the offset atomic.** Each `write` on an `O_APPEND` descriptor is positioned at the current end-of-file as one operation, so multiple processes appending to the same log do not overwrite each other. Combined with the serialization above, line-oriented logging from many processes into one file works in practice on local filesystems — **[Common practice]**, not a portable guarantee, and false on NFS.

**`mkdir`, `link`, `unlink`, and `open(O_CREAT|O_EXCL)` are atomic** — exactly one caller succeeds — which is why a lock file created with `O_EXCL` is a valid mutual-exclusion primitive between processes on one machine (and only on one machine; [Module 01's lease](../01-engineering-foundations/06-failure-first.md) is for the distributed case).

## What survives a crash

Atomic *with respect to other processes* and atomic *across a power failure* are different promises. After a crash, a filesystem guarantees its *own* structures are consistent — the journal (ext4, xfs) replays metadata operations so that directories, inodes, and block maps are not corrupt. It does **not** guarantee your data is there:

- ext4's default `data=ordered` journaling writes a file's data blocks before committing the metadata that references them, so a file never contains stale garbage from a previous owner of its blocks — but the last few seconds of writes (up to the journal commit interval, 5 s by default) may be lost entirely. **[Implementation detail]**.
- A rename that was not fsynced (the directory, Chapter 7) may be undone: after the crash, the old file is back. ext4 added heuristics in 2009 (`auto_da_alloc`) to flush data on rename-over-existing and on truncate-then-write, because so many applications assumed it — a workaround in the taxonomy sense, and one other filesystems do not share.
- The 2014 study "All File Systems Are Not Created Equal" ran real applications' update protocols against a model of six filesystems' crash behaviors and found that most applications — including databases — assumed properties their filesystem did not provide. The lesson for you: **the safe recipe is filesystem-independent** — write the temp file, `fsync` it, `rename`, `fsync` the directory — and anything less is a bet on which filesystem is underneath.

## The filesystems you will meet

| Filesystem | Where | What matters |
|---|---|---|
| **ext4** | Most Linux distributions' default | Journaled metadata, ordered data; extents; 5 s commit interval; delayed allocation. Solid, well understood. |
| **xfs** | RHEL/Rocky default; databases; large files | Parallel metadata, excellent for large files and directories and many concurrent writers; cannot shrink. |
| **btrfs / ZFS** | Snapshots, checksums | Copy-on-write: every write goes to a new location; data checksums catch bit rot; snapshots are cheap; write amplification and fragmentation for database-style random writes. |
| **tmpfs** | `/dev/shm`, `/run`, Kubernetes `emptyDir` with `medium: Memory`, `docker run --tmpfs` | RAM-backed; counts against memory limits; `fsync` is a no-op (Chapter 7 measured 2 µs); gone on reboot. |
| **overlayfs** | Every container's root filesystem | A read-only stack of image layers with a writable layer on top. Reading is nearly free; the *first write to a file from a lower layer copies the whole file up* to the writable layer (a 1 GB file, modified by one byte, costs a 1 GB copy). The writable layer is deleted with the container. Data belongs in volumes. |
| **9p / virtiofs / gRPC-FUSE** | Docker Desktop and other VM-based Docker bind mounts on macOS and Windows | Not Linux semantics. Slower by an order of magnitude; `fsync`, `mmap`, file locking, and `inotify` behave differently or not at all. Never measure storage on one, and never trust durability through one. |
| **NFS / SMB** | Shared storage | Close-to-open consistency at best; `O_APPEND` and locks are unreliable; latency is a network round trip. |

The lab container shows three of these at once (`df -hT`):

```
Filesystem Type     Mounted
overlay    overlay  /
tmpfs      tmpfs    /scratch
C:\        9p       /work
```

The container's root is overlayfs; `/scratch` is the `--tmpfs` mount; `/work` is the repository, bind-mounted from Windows through 9p. Every experiment in this module writes to `/tmp` (overlay, on the VM's ext4 disk) or `/scratch` (tmpfs) — not `/work` — for exactly the reasons in the table. `findmnt` or `cat /proc/self/mounts` answers "what is under this path" on any host; ask it before believing a benchmark or a durability claim.

## Operational habits

- **Replace files by rename**; never truncate-and-rewrite anything another process reads. Configuration, certificates, feature-flag snapshots, generated artifacts: temp file in the same directory (rename cannot cross filesystems), `fsync`, `rename`, `fsync` the directory if the change must survive a crash.
- **Rotate logs by reopening**, not by deleting; find deleted-but-open files with `lsof +L1` when `df` and `du` disagree.
- **Mount with `noatime` or rely on `relatime`** (the default): with strict `atime`, every read updates the inode — a write per read.
- **Watch inodes** (`df -i`) on volumes that hold many small files: caches, temp directories, build outputs.
- **Know the mount** under every path a service writes to: overlay (ephemeral, copy-up cost), tmpfs (RAM, memory-limited), a volume (persistent, real filesystem), a network mount (different semantics). `docker inspect` and `kubectl describe` tell you which; `findmnt` tells you from inside.
- **Sparse files and `fallocate`**: a file can have a size larger than its allocated blocks (`du --apparent-size` vs. `du`); `fallocate` reserves blocks up front so that a write-ahead log does not fail with `ENOSPC` mid-record.

## Experiment

The claim under test: *rename is atomic and overwrite is not; deleted files hold space while open; the same path can be three different filesystems.*

```bash
go run ./02-operating-systems/atomicrename
go run ./02-operating-systems/unlinkopen
df -hT /tmp /scratch /work; findmnt -T /tmp
go run ./02-operating-systems/writepath -dir /tmp; go run ./02-operating-systems/writepath -dir /scratch
```

Predict, then change:

1. In `atomicrename`, remove the `f.Sync()` from the rename path. How many partial reads now? (None — the reader still sees whole files. What did you lose instead, and when would you notice?)
2. Add a third mode: open the target with `O_WRONLY` *without* `O_TRUNC` and write the same-length payload in place. Predict the partial-read fraction; run it; explain the result using how `read` and `write` interact on a page.
3. Create a 1 GB file in a Docker *image* (a `RUN` line in a Dockerfile), then in a container modify one byte of it and time the write. Then do the same on a volume. This is overlay copy-up, measured.
4. In `unlinkopen`, after the unlink, copy the file's contents out through `/proc/self/fd/N`. You have just recovered a deleted file; say when this trick works and when it does not.

## Exercises

1. **Debugging.** `df` says a 500 GB volume is 97% full; `du -sh /` says 120 GB. Give the command that finds the difference, explain the mechanism, and say what to do — and what *not* to do — to reclaim the space without restarting the process.
2. **Design.** A service must atomically publish a new version of a 200 MB index file that other processes on the host memory-map. Design the publish protocol, including what happens to readers that mapped the old version, and what the directory fsync protects against.
3. **Reasoning.** Explain why `rename` cannot cross filesystems and what `mv` does instead in that case. What does that mean for "atomic replace" when the temp directory is a different mount from the target?
4. **Estimation.** A cache directory stores 50 million objects averaging 1.5 KB. Estimate disk space (with 4 KiB blocks), inode usage, and what happens on an ext4 volume created with defaults for a 100 GB disk (`mkfs.ext4` allocates one inode per 16 KiB by default — **[Implementation detail]**).
5. **Reading.** Read the abstract and section 4 of "All File Systems Are Not Created Equal" (OSDI 2014). Pick one application it analyzes; state the assumption it made and the filesystem on which that assumption was false.

## Common misconceptions

- **"Overwriting a file is fine if the write is small."** A concurrent reader can see the truncated file regardless of size; measured at 98.7% bad reads. Rename.
- **"`rm` frees the space."** It removes a name. Space is freed when the last open descriptor closes.
- **"The container's filesystem is a filesystem."** It is overlayfs over image layers, with copy-up on first write and no persistence. Use volumes.
- **"The journal protects my data."** It protects the filesystem's metadata. Your last seconds of data, and un-fsynced renames, are not covered.
- **"Bind mounts on Docker Desktop are just slower."** They are a different filesystem with different semantics; durability and locking claims do not transfer.

## Interview perspective

"How do you safely update a config file that a running service reads?" wants temp-fsync-rename-fsync and the reason overwrite fails. "Disk full, `du` finds nothing" wants deleted-but-open files and `lsof +L1`. "Why is I/O slow in the container?" wants overlayfs and volumes. Each has a one-line weak answer (`echo > file`; "reboot"; "Docker is slow") and a mechanism-level strong one.

## Solution to the prediction

Overwriting in place: **most reads** — 98.7% in the measurement — see an empty or partial file, because `O_TRUNC` empties it and the reader races the refill. Temp + fsync + rename: **none**, because `rename` is atomic with respect to lookups. The deleted 512 MiB file: **not free** until the process closes it; `df` shows it, `du` cannot, and `/proc/<pid>/fd` marks it `(deleted)`.

## Summary

- Inodes hold metadata and block maps; directories map names to inodes; hard links are extra names; space is freed when the link count is zero *and* nothing holds the file open.
- `rename` is atomic for other processes and is the correct way to replace a file; overwrite in place exposes partial content almost always; `write` is not atomic across a crash (torn writes) and only serialized among writers.
- Journals protect filesystem metadata after a crash, not recent data or un-fsynced renames; the safe recipe is temp, `fsync`, `rename`, `fsync` directory, on every filesystem.
- ext4 and xfs are the workhorses; tmpfs is RAM; overlayfs is a container's ephemeral, copy-up root; 9p/virtiofs bind mounts are not Linux filesystems — `findmnt` before trusting a path.
- Rotate logs by reopening, replace files by rename, watch inodes, know the mount.

## Further reading

- [All File Systems Are Not Created Equal: On the Complexity of Crafting Crash-Consistent Applications](https://www.usenix.org/conference/osdi14/technical-sessions/presentation/pillai) — Pillai et al., OSDI (paper, 2014). The study that showed real applications assuming crash properties their filesystems lack; sections 2–4 are essential.
- [Ext4 Disk Layout](https://docs.kernel.org/filesystems/ext4/index.html) and [ext4 data=ordered](https://docs.kernel.org/admin-guide/ext4.html) — kernel documentation, `Documentation/filesystems/ext4/` (docs). What the journal does and does not cover, and the `auto_da_alloc` heuristics.
- [`rename(2)`](https://man7.org/linux/man-pages/man2/rename.2.html), [`unlink(2)`](https://man7.org/linux/man-pages/man2/unlink.2.html), [`open(2)`](https://man7.org/linux/man-pages/man2/open.2.html) (`O_EXCL`, `O_APPEND`), [`stat(2)`](https://man7.org/linux/man-pages/man2/stat.2.html), [`mount(8)`](https://man7.org/linux/man-pages/man8/mount.8.html) (overlay section) — Linux manual pages (docs). The atomicity statements and the overlayfs copy-up semantics, in the words that count.
