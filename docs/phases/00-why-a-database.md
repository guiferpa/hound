# Phase 00 — Why a database?

> Hound can store and read back key-value pairs through its storage port, and
> a test suite shows exactly how a plain file fails at being a database.

## Problem

An application that writes its data to a file seems to need no database. The
[README](../../README.md#why-a-database-and-not-just-a-file) lists what goes
wrong. This phase proves it with code: it builds the simplest store that could
work, then writes a test for every way it breaks.

Nothing existed before this phase, so the "previous pain" here is a belief:
*a file is enough*. By the end of the phase, four failing scenarios and one
benchmark answer it:

| Scenario | What happens | Test |
|---|---|---|
| Crash halfway through a write | Every read fails, including reads of old keys and of writes made after the restart | `TestFailureTornWrite` |
| Crash between the two writes of a transfer | Money disappears | `TestFailureNoAtomicity` |
| Two processes increment one counter | One increment is lost | `TestFailureLostUpdate` |
| 1000 overwrites and a delete | 1001 lines on disk for zero live keys | `TestFailureUnboundedGrowth` |
| Read one key from a big log | 100k lines take ~11 ms, 100x the time for 1k lines | `BenchmarkGet` |

## Concepts

**Key-value store.** A map kept on disk: you `Put` a value under a key, `Get`
it back, `Delete` it. Keys and values are plain bytes, and the store does not
know what they mean.

**Ordered key-value store.** A key-value store that also keeps its keys sorted
byte by byte, so it can answer a **range query**: every key between a start
and an end, in order (`Scan`). Ordering is what lets a relational database sit
on top: a table becomes every key that starts with the table's prefix, and
`WHERE id BETWEEN 10 AND 20` becomes one scan. See
[From tables to keys](../ARCHITECTURE.md#from-tables-to-keys).

**Port and adapter.** The **port** is the interface the database core talks
to (`storage.Engine`). An **adapter** is one implementation of it. The naive
store is the first adapter. The skip list, B+Tree and LSM-Tree adapters come
later, and the core never changes when one is swapped for another. See
[The storage port](../ARCHITECTURE.md#the-storage-port).

**Append-only log.** A file that is only ever written at its end. Existing
bytes are never changed. Appending is the cheapest write a disk can do, and
a write can never damage older data in place. The cost moves to reads: to
know the current value of a key, you read the whole history.

**Last write wins.** Replaying the log from the start, each line for a key
replaces whatever the previous lines said. The last line for a key is its
current value.

**Tombstone.** In an append-only log, nothing can be erased, so a delete is a
new line saying "this key is gone" (`DEL <key>`). Replay treats it as the key's
final state. Tombstones take space until something rewrites the log without
them. That process is **compaction**, the job of the LSM-Tree in Phase 15.
Compaction has a trap real systems hit: drop a tombstone too early, and an
older copy of the value, in a file not yet compacted or on a replica that
missed the delete, comes back to life. Cassandra calls these **zombies** and
keeps tombstones for `gc_grace_seconds` (10 days by default) to prevent them.

**Torn write.** A write the process started but did not finish: a crash or
power cut leaves only the first bytes of a record on disk. The reader later
sees something that is neither the old state nor the new one.

**Atomicity.** A group of writes happens entirely or not at all. One `Put`
on its own is close to atomic here, but two Puts are not: a crash between
them is visible.

**Durability.** Once a write is reported as successful, it survives a crash.
`write(2)` only copies bytes into the kernel's page cache. They reach the disk
later, when the kernel flushes them or when the program calls `fsync`. The
naive store never calls `fsync`, so a power cut can lose writes it already
reported as done.

**Lost update.** Two clients read the same value, both compute a new one from
it, and both write. The second write overwrites the first, as if the first
had never happened. A lock inside one process cannot prevent it when two
processes share the file.

## Data structures & algorithms

### The log on disk

One record per line, with hex-encoded keys and values so any byte, newline
included, fits on a text line:

```
offset  line
0       PUT 61 31\n        a = "1"
10      PUT 62 32\n        b = "2"
20      PUT 61 33\n        a = "3"   (replaces line 0)
30      DEL 62\n           b deleted (tombstone)
        ▲
        every write appends here; no byte above ever changes
```

The live state is never stored anywhere. Every read rebuilds it by replaying
the whole log:

```
replay:  PUT a=1   →  {a:1}
         PUT b=2   →  {a:1, b:2}
         PUT a=3   →  {a:3, b:2}
         DEL b     →  {a:3}
```

`Get(a)` replays and keeps only the lines for `a`. `Scan` replays into a map
of live keys, keeps those in range, and sorts them, because the log is in
arrival order, not key order.

### Insertion sort

`Scan` sorts its matches with a hand-rolled insertion sort. It grows a sorted
prefix one element at a time, shifting larger keys right to open a slot:

```
[3 5 8 | 4 1]   take 4: shift 8, 5 right  →  [3 4 5 8 | 1]
[3 4 5 8 | 1]   take 1: shift all right   →  [1 3 4 5 8]
```

It is stable, sorts in place, and runs in O(n) time on input that is already
sorted. A real engine keeps keys sorted on disk and never sorts at read time.

### Costs

n is the number of lines ever written, live or dead. k is the number of live
keys a scan returns.

| Operation | Time | Space | Notes |
|---|---|---|---|
| `Put` | O(1) | O(1) disk per call | one append, never reads |
| `Delete` | O(1) | O(1) disk per call | appends a tombstone; the log never shrinks |
| `Get` | O(n) | O(1) | replays every line |
| `Scan` | O(n + k²) | O(live keys) | replay into a map, then insertion sort |
| Disk used | — | O(n) | grows with every write, not with the data |
| Insertion sort | O(k²) worst, O(k) sorted | O(1) | stable |

Measured on an Apple M4 (`make bench BENCH=. PKGS=./internal/storage/naive`):

| Lines in log | `Get` | `Put` |
|---|---|---|
| 1,000 | ~0.19 ms | ~1.3 µs |
| 10,000 | ~1.1 ms | ~1.3 µs |
| 100,000 | ~11.6 ms | ~1.3 µs |

Each row has 10x the lines of the one above. `Get` is about 10x slower per
row, which is what O(n) means in practice. `Put` stays flat. These numbers
are the baseline every later adapter is measured against.

## Implementation walkthrough

```
internal/storage/
├── storage.go          the port: Engine, Iterator, ErrNotFound/ErrEmptyKey/ErrClosed
├── example_test.go     runnable examples of every port operation
└── naive/
    ├── record.go       one log line: encode and strict decode
    ├── store.go        Open, Put, Delete, Get, Close, replay
    ├── scan.go         Scan, inRange, insertionSort, the snapshot iterator
    ├── failure_test.go the failure modes, asserted
    └── bench_test.go   Get and Put against log size
```

Decisions, each with the commit that made it:

- **The port first, with no implementation** (`storage: define the ordered
  key-value port`). The core depends on an interface it owns, so every adapter
  can be tested against the same promises.
- **A text log with hex fields** (`naive: encode operations as append-only
  log lines`). You can `cat` the file and read it. Hex costs twice the bytes, and
  this phase cares more about legibility than size.
- **A strict decoder.** A line missing its newline, a bad hex digit, or an
  extra field is `ErrCorrupt`, never a guess. That strictness is what makes the
  torn-write test fail loudly instead of returning wrong data.
- **One mutex around everything.** Goroutines inside one process see a
  consistent log. The lost-update test shows the mutex stops at the process
  boundary.
- **A snapshot iterator.** `Scan` copies the matching pairs before returning,
  so a write during iteration cannot change what the caller sees.
- **Failure tests that pass when the store fails** (`naive: test the failure
  modes of the naive store`). Each test names the assumption it breaks and the
  phase that fixes it.

The torn-write test in short:

```go
line := record{op: opPut, key: []byte("b"), value: []byte("2")}.encode()
appendRaw(t, path, line[:len(line)/2]) // the crash: half a line, no '\n'

s = reopen(t, s, path)
_, err := s.Get([]byte("a"))           // "a" was written before the crash
// err is ErrCorrupt: one torn tail poisons every read
```

## Trade-offs & alternatives

**The naive assumptions.** Each one keeps the store short, each one is
false in production, and each one has a phase that removes it:

| Assumption | How it fails | Fixed in |
|---|---|---|
| The data stays small | `Get` and `Scan` read every line: O(n) | Phase 02 (skip list), Phase 09 (B+Tree) |
| The process never crashes mid-write | A torn tail makes every read fail | Phase 12 (checksummed WAL, truncate on recovery) |
| Disk writes are durable on return | No `fsync`: a power cut loses acknowledged writes | Phase 12 (`fsync` on commit) |
| There is a single writer | Two processes on one file lose updates | Phase 06 (one server owns the file), Phase 13 |
| Disk space is endless | Overwrites and tombstones pile up forever | Phase 09 (update in place), Phase 15 (compaction) |
| Related writes never split apart | A crash mid-transfer destroys money | Phase 12 (WAL), Phase 13 (transactions) |

**Alternatives we passed on:**

- **Rewrite the whole file on every write.** Reads of the current state become
  easy, but each write costs O(data size), and a crash mid-rewrite loses
  everything. The write-to-a-temp-file-then-`rename` trick makes it atomic
  and is a fine answer for small config files. It does not scale for a
  database.
- **Update records in place in a text file.** A longer value does not fit in
  the old slot. Fixed-size slots inside fixed-size pages solve that: Phase 07.
- **Keep the live map in memory and append for durability.** That design is
  Bitcask (below). It makes `Get` O(1), but every key must fit in RAM, and the
  map is lost on restart and rebuilt from the log. Hound gets there in steps
  instead: an in-memory ordered index (Phase 02), then an on-disk one
  (Phase 09).
- **Binary encoding.** Smaller and faster to parse, but the file can no longer
  be read with `cat`. The pager (Phase 07) goes binary when there is a reason
  to.

## Real world

- **Bitcask** (Riak's storage engine) is the naive store plus one idea: an
  in-memory hash map from each key to its latest offset in the log. `Get` is one
  seek, writes are appends, and a background merge compacts old files. Its
  limit is the one named above: every key must fit in RAM.
- **Every WAL** (PostgreSQL's WAL, SQLite's rollback journal and WAL mode,
  InnoDB's redo log, RocksDB's WAL) is an append-only log like this one,
  plus a checksum per record, `fsync` at commit, and recovery that stops at the
  first bad record instead of failing. That is Phase 12.
- **LSM-Trees** (RocksDB, LevelDB, Cassandra) keep the append-only idea for
  all data: writes go to a memory table and are flushed as sorted files, with
  tombstones and compaction. That is Phase 15.
- **fsyncgate (2018).** PostgreSQL retried `fsync` after a failure, assuming the
  dirty pages were still pending. On Linux they had been dropped, so the
  retry "succeeded" and data was silently lost. The fix was to crash and
  recover from the WAL instead. Durability is harder than calling `fsync`.
- **Uber's Schemaless** stores everything as append-only cells keyed by
  (row key, column name, ref key) on top of MySQL. It never updates a cell: a
  new version is a new cell. This is the same append-only, last-write-wins
  idea, at Uber's scale.

## Interview angle

**Numbers to know:**

- Append-only log: write O(1), read O(n), disk O(total writes).
- Hash index over a log (Bitcask): read O(1), but all keys must fit in RAM,
  and there are no range queries.
- Insertion sort: O(n²) worst, O(n) on sorted input, stable, in place.

**Likely questions:**

1. *Why not just write to a file?* Lookups are O(n) without an index. A crash
   leaves torn records. Concurrent writers lose updates. Nothing makes several
   writes atomic, and without `fsync` a reported write can vanish. A database
   exists to solve these five problems.
2. *How does an append-only store delete?* It appends a tombstone. Reads treat
   it as "absent", and compaction later drops the dead versions and, once it
   is safe, the tombstone itself. Drop it too early and deleted data
   resurrects (Cassandra's zombies).
3. *What does `fsync` guarantee that `write` does not?* `write` returns once
   the bytes are in the kernel's page cache. `fsync` returns once the device
   reports them stored, so they survive a power cut. It is slow, milliseconds
   on many disks, which is why databases group commits into one `fsync`.
4. *Design a key-value store* (a common system design warm-up). Start here:
   an append-only log, then add an in-memory index (Bitcask), then sorted runs
   and compaction (LSM), or pages and a B+Tree. Name each trade-off along the
   way.

**Coding equivalents:**

- LeetCode 706, *Design HashMap*, and 981, *Time Based Key-Value Store*.
  981 is last write wins with history: binary-search the versions of a key.
- LeetCode 147, *Insertion Sort List*.
