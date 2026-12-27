---
title: "The files were there. The list of the files wasn't"
sidebar_label: "Case study: object storage"
description: "10 billion files with 10 PB. Pieces need half the disks of three copies, but 10 + 4 doesn't survive the loss of a zone, and 9 + 6 survives it only on paper. A wrong byte spreads through a repair without any error message, and the most important 2 TB aren't files at all."
---

# The files were there. The list of the files wasn't

On February 28, 2017, at 9:37 in the morning, somebody at Amazon S3 wanted to remove a few servers and [entered one value incorrectly](https://aws.amazon.com/message/41926/). More servers disappeared than planned, among them many of the *index subsystem*. It knows the name and the place of every file in the region. It had to be started again completely, and nobody had done that with a system of this size "for many years".

Until 12:26, nobody could read a file. New ones could be written again at 1:54 PM. Everything that kept its files there stood still, other Amazon services included. And for two hours, Amazon's own status page couldn't show the problem, because it depended on S3.

Now read the report again and look for lost files. There's no word about them. The disks had been turning all morning, full of data. It's just that nobody knew what was where.

:::note[Attempt first]
Take 45 minutes and an empty [design sheet](./01-the-design-method.md#the-design-sheet). Design a store for files: write, read, delete, never change. There are 10 billion files with 10 PB, and 10 million new ones per day (10 TB). At the peak, 50,000 are read per second. Three zones are available, and a disk of 20 TB can do 120 reads per second. A file must still be there after ten years, even if a whole zone is lost.

Predict as well: (a) You cut data into 10 pieces and calculate 4 more, so that any 10 of the 14 are enough. That's 1.4 times the data instead of 3 times. Is it safer than three copies, or less safe? (b) 1,000 disks run for ten years. About 50 times, a disk returns wrong bytes without an error message. If nobody looks for them, how often does one of these errors spread to another disk?
:::

## The hard part

*Something is always broken, and nobody may ever notice it. Not even after ten years.*

## Pieces instead of copies

If you know two of the numbers in *a + b = c*, you know the third one. In the same way, you can cut data into nine pieces and calculate six more, so that *any* nine of the fifteen are enough. That's called Reed–Solomon, and in `piecelab` it's 150 lines of Go: a matrix, and school arithmetic with bytes.

The lab puts the pieces into three zones, takes them away in every possible combination, and tries to get the data back:

| | Stored | Any disks | A zone | A zone and a disk | Read to repair 1&nbsp;GB |
|---|---:|---:|---|---|---:|
| 2 copies | 20.0 PB | 1 | yes | **no** | 1 GB |
| 3 copies | 30.0 PB | 2 | yes | yes | 1 GB |
| 10 + 4 pieces | 14.0 PB | 4 | **no** | **no** | 10 GB |
| 12 + 2 + 2 pieces | 13.3 PB | 3 | **no** | **no** | 6 GB |
| 6 + 3 pieces | 15.0 PB | 3 | yes | **no** | 6 GB |
| **9 + 6 pieces** | **16.7&nbsp;PB** | **6** | yes | yes | 9 GB |

Look at 10 + 4. It survives any four disks, twice as many as three copies. But 14 pieces in three zones means that one zone has five of them. If this zone fails, it's over. **What a scheme survives is a question of where the pieces are, and not only of how many there are.**

(The fourth line is [Azure's idea](https://www.usenix.org/conference/atc12/technical-sessions/presentation/huang): small groups with their own sum, so that one lost piece needs six others and not twelve.)

So for three zones, take 9 + 6. It survives as much as three copies, and more, with 13 PB less.

## It survives, but does it work?

A disk isn't slow because it's full. It's slow because its arm has to move. 120 times per second is the limit, and [it was the same 20 years ago](https://www.allthingsdistributed.com/2023/07/building-and-operating-a-pretty-big-storage-system.html). So count movements:

| 50,000 reads per second | Disks | A read needs | Disks are busy | If a zone is away |
|---|---:|---:|---:|---:|
| Every file cut into pieces | 1,042 | 9 | **360%** | 540% |
| Files packed, 1 GB per piece | 1,042 | 1 | 40% | **220%** |
| The same, and new files as copies too | 1,098 | 1 | 38% | 87% |
| Three copies of everything | 1,875 | 1 | 22% | 33% |

**Don't cut files. Cut packages of files.** Thousands of files go into one package of 9 GB, and *this* is cut into nine pieces of 1 GB. Then a small file lies completely inside one piece, and one movement is enough.

Now lose a zone. On paper, 9 + 6 survives that. But a third of the files were in pieces that are gone. For each of them, nine other pieces have to be read, on the disks that are left. That's 2.2 times as much as they can do. **The data is safe, and the service is down.**

The way out: files are read when they're young. At Facebook, requests for most kinds of files [fell to a hundredth within 60 days](https://www.usenix.org/conference/osdi14/technical-sessions/presentation/muralidhar). So files of the last 30 days exist as three copies, and only after that do they become pieces. If they get 80% of the reads, the disks are 87% busy when a zone is away. That's tight, and it works. It costs 5% more disks.

## Missing isn't the same as wrong

A disk can fail in two ways. It can say "I can't". Or it can return something else, and say nothing. In a study of [1.53 million disks](https://www.usenix.org/conference/fast-08/analysis-data-corruption-storage-stack), the second kind happened to 0.66% of the cheaper ones within 17 months.

The lab does it with real data:

| | Result |
|---|---|
| Six of fifteen pieces are missing | rebuilt, every byte is right |
| One piece is missing, and 100 bytes of another one are wrong | rebuilt, *no error message*. 100 bytes of the new piece are wrong too |
| The same, with a checksum for every 64 KB | the damaged piece is left out, every byte is right |

The arithmetic repairs what's missing. It can't know what's wrong. Without a checksum, a repair makes *new* damage, in the same places, on a healthy disk. **A checksum turns something wrong into something missing, and for that we have a cure.**

Then somebody has to look. Ten years with 1,042 disks, on average over 2,000 runs. 156 disks die, and 49 pieces are damaged silently:

| Every byte is read again | Found after | Still there at the end | Used to repair another piece |
|---|---:|---:|---:|
| never | | 45 | **21** |
| once a year | 180 days | 2 | 3 |
| every 9 days | 5 days | 0 | 0.1 |

Without looking, nearly half of the damaged pieces are used for a repair at some time. That's no surprise: with 9 + 6, each repair reads nine others. Looking every nine days costs a tenth of the disks' speed, all the time, for ever. Amazon has [a whole group of services](https://aws.amazon.com/blogs/aws/twenty-years-of-amazon-s3-and-building-whats-next/) that do nothing else.

## The list

For each file, one line: name, package, position, length, checksum, owner. That's about 200 bytes, so 10 billion files need **2 TB**. That's 0.02% of the data, and every single request needs it.

Two things are good about it. First, it's a table with 10 billion short rows and one question: "where is this name?" So it fits into eight PostgreSQL servers, divided by a hash of the bucket and the name. No new kind of database is needed. Dropbox stores exabytes, and [its list is in MySQL](https://dropbox.tech/infrastructure/inside-the-magic-pocket).

Second, you can make it independent. Every package gets a table of contents at its end. If the list is lost, it can be built again from there: each disk reads its tables for 18 seconds, and then the databases write rows for an hour (at [38 µs per row](./02-building-blocks.md), with 16 processors in each server). Without them, all the data would have to be read, 13 hours, and nobody would know the names.

And the size depends on the *number* of files. If they had 10 KB on average instead of 1 MB, the list would be 200 TB, and it would be the main system.

## The architecture

```mermaid
flowchart LR
  C["PUT"] --> F["Front"]
  F -- "1. three copies" --> Y[("Young files,<br/>open packages")]
  F -- "2. then the row" --> I[("The list<br/>2 TB, 8 parts")]
  Y -- "full, 30 days old" --> P[("9 + 6 pieces<br/>in three zones")]
  P -.- X["Looks at every byte<br/>every 9 days,<br/>repairs"]
```

The order is everything. **First the bytes, then the row.** If the program crashes between the two, there are bytes that nobody knows. That's garbage, and it can be cleaned up. The other way around, there would be a name without a file.

```yaml
PUT 200: "on three disks in three zones, and its name is in the list"
GET:     "the complete file with a matching checksum, or an error"
DELETE:  "gone from the list now, from the disks after 30 days"
```

| Rejected | Because | What would change our mind |
|---|---|---|
| Three copies of everything | twice the disks | less than a petabyte, or most files are read all the time |
| 10 + 4 | doesn't survive the loss of a zone | one more copy in another region, or a file that can be made again |
| One file per file in a normal file system | the list of names doesn't fit into memory, so [three movements instead of one](https://www.usenix.org/conference/osdi10/finding-needle-haystack-facebooks-photo-storage) | fewer than 100 million files |
| Building it ourselves in the cloud | $290,150 per month for rented machines with 9 + 6, while S3 costs $232,786 with requests | own data centers, and people who want to do this for ten years |

The last line is the most important one. **[Approximation]** (AWS list prices, December 2026.) Renting the disks alone is more expensive than the finished service, before anybody has written a line. Design it to understand it. Then use S3.

**Promises.** A file that we've confirmed survives a zone and a disk. A read never returns wrong bytes. A new file can be read at once, everywhere.

**Five failures.**

1. *A disk dies,* 16 times a year. The other disks share the work. Packages that have lost two pieces come first.
2. *A zone is away.* **Don't repair.** It's probably back in an hour, and copying a third of everything would finish off the other two. In 2011, a network mistake at Amazon made [many storage servers look for new partners at the same time](https://aws.amazon.com/message/65648/). The mistake was corrected quickly. Repairing what the storm had done took three days. The rule: if more than 1% of the disks disappear at once, a person decides.
3. *The list is away.* So it's divided into [cells](../10-scalability/05-partitioning-and-sharding.md#limit-the-damage-shuffle-sharding-and-cells), a part can only take down its own share, and starting it from nothing is practised twice a year.
4. *The cleaner deletes too much.* It looks for bytes that aren't in the list. If its copy of the list is three days old, all files from these three days look like garbage. It only touches what's older than 30 days, it first *marks*, and it stops when it finds more than usual. **The most dangerous program in a store is the one that cleans up.**
5. *Our own application crashes* between saving a file and its own row. The same rule applies there: file first, then the row, and a job that removes what nobody mentions after a week.

**Attackers.** A stolen key can delete everything, so deleted files stay for 30 days, and [one copy can't be deleted by anybody](../17-reliability/08-backups.md). Uploads go through a signed address that's valid for minutes, for one name, one size and one type. And files from users are served from a different domain, or an uploaded page [runs with your users' rights](../19-security/08-data-that-becomes-code.md).

**What we watch.** Not "lost files". That's zero until it's too late. We watch *the smallest reserve*: how many more pieces may the worst package lose? For 9 + 6, it's normally six, and after a disk failure five. Below three, somebody gets up. The second number is the age of the oldest check. The third one: every minute, a program writes a file, reads it, and compares.

## Ten times, a hundred times

At **10×**, 100 PB and 10,000 disks, a disk dies every two or three days. Repairing isn't an event any more, it's a flow. More disks make it easier: each has less to do for it.

At **100×**, an exabyte, the problem changes. Disks grow, and their arms don't get faster. At 20 TB, a disk has six movements per second for each terabyte. At 40 TB, it has three. So quiet and popular files have to be mixed on every disk, and [this becomes the real work](https://www.allthingsdistributed.com/2023/07/building-and-operating-a-pretty-big-storage-system.html).

At **a hundredth**, 100 TB, S3 costs $2,250 per month. If the files have to stay in your own building, take a finished system for five machines, and spend your time on testing the restore.

## What breaks this design?

- **Tiny files.** Ten billion files of 500 bytes are 5 TB of data with 2 TB of list. Then the data belongs into a database.
- **Lists of names.** "Show all files that begin with `2026/12/`" is easy in one ordered table, and hard in eight that are divided by a hash. Keep such lists in your own database.
- **All disks from one delivery.** The calculation assumes that they fail independently. They have the same age, the same software and the same mistakes. Mix them.
- **Deleting means rewriting.** A deleted file leaves a hole in a package. When a third of a package is holes, the rest moves to a new one. This needs movements too, and nobody has planned them.

## Experiment

```bash
cd projects/labs
go run ./20-system-design/piecelab     # 5 s, 600 MB of memory
```

1. Add `pieces(10, 5)` to the list in `main`. It stores 10% less than 9 + 6. Predict what it survives before you start it. What do you pay for the 10%?
2. The next generation of disks has 40 TB (`diskTB`). Predict all four values of "disks are busy". Which designs still work when a zone is away?
3. Only half of the reads are for young files (`young` = 0.5). What does the loss of a zone do now? Find a repair that isn't "more disks".

## Exercises

1. **Calculation.** 200 million photos of 3 MB each, in three zones. How many disks of 20 TB (80% full) are needed with three copies, with 9 + 6, and with 6 + 3? What does S3 cost per month at $0.022 per GB?
2. **Decision.** Copies, pieces, or a table in the database: (a) profile pictures of 40 KB that are read a thousand times a day, (b) invoices as PDF that must be kept for ten years, (c) 2 KB of settings for each user, (d) thumbnails that can be made again from the original?
3. **Debugging.** Your application stores uploads in S3 and a row in PostgreSQL. A check finds 41,000 files without a row, and 12 rows without a file. Explain both numbers. Which one worries you, and what do you look at first?
4. **Design.** Write the rules for the cleaner: what may it delete, after which time, how much per day, who's told, and how do you undo a mistake?

## Common misconceptions

- **"Eleven nines mean that my files are safe."** They're about disks. Most files are deleted by their owners, or by a program with their owners' key.
- **"More pieces are always safer."** 14 pieces were less safe than three copies, as soon as a zone failed.
- **"The disk would report an error."** Usually. Your design is for the other times.
- **"Object storage is a file system in the cloud."** In an ordinary bucket, there are no folders, nothing can be changed in the middle, and renaming is copying.

## Interview perspective

"Design S3" or "design a photo store" tempts people to spend 40 minutes on uploading. Draw two boxes instead: the bytes and the list. Say what each needs. Then ask how many zones there are, because that decides the scheme. Strong candidates say that they'd first use S3, and what it would cost. Very strong ones talk about the cleaner, and about reading every byte again, without being asked.

## Solution to the prediction

(a) **Both.** 10 + 4 is safer against single disks (four instead of two), and less safe against the loss of a zone: one zone holds five pieces, and only four may be missing. (b) **21 times.** Nearly half of the 49 damaged pieces are read for a repair at some time. Without checksums, this makes a new wrong piece each time.

## Summary

- Pieces instead of copies save half of the disks. Where they lie decides what they survive.
- Surviving isn't enough. Calculate how busy the disks are while something is broken.
- Pack small files, then cut the package.
- A checksum turns "wrong" into "missing". Then somebody has to read everything again, all the time.
- First the bytes, then the row. The list is small, everything depends on it, and it must be possible to rebuild it.

## Further reading

- Doug Beaver and others, [*Finding a Needle in Haystack: Facebook's Photo Storage*](https://www.usenix.org/conference/osdi10/finding-needle-haystack-facebooks-photo-storage), OSDI 2010 (type: paper). How to get from ten movements to one. The list of files in memory is the whole trick.
- Andy Warfield, [*Building and operating a pretty big storage system called S3*](https://www.allthingsdistributed.com/2023/07/building-and-operating-a-pretty-big-storage-system.html) (type: article). Disks as jumbo jets over grass, and why the reviews of changes ask "what could make us lose data?"
- James Cowling, [*Inside the Magic Pocket*](https://dropbox.tech/infrastructure/inside-the-magic-pocket) (type: article). A complete, readable design by people who left S3: packages, cells, pieces, and a list in MySQL.
