# Roadmap

Target: a working client-server relational database, built in ~57 hours
(about 2h/day from 2027-01-01 to 2027-01-28), with 2027-01-29..31 reserved for
review before the interview on ~2027-01-31.

Each milestone leaves a fully working database; later phases make it better,
never make it work for the first time.

Status: ⬜ planned · 🔨 in progress · ✅ done. Step-by-step progress, with
every pull request, lives in [`PROGRESS.md`](PROGRESS.md).

## Phases

| # | Phase | Data structures & algorithms | Est. | Σ | Status |
|---|---|---|---|---|---|
| 00 | **[Why a database?](phases/00-why-a-database.md)** The ordered key-value **storage port**, a naive append-only file adapter, and tests that expose its failures | linear scan O(n), torn writes | 3h | 3h | ✅ |
| 01 | **Skeleton**: storage contract test suite, `cmd/houndd` stub, `hound kv` debug commands (`put`/`get`/`del`/`scan`) over the naive store, in dev builds only (`-tags dev`), import-direction check | interface design, contract tests | 2h | 5h | ⬜ |
| 02 | **Skip list** in-memory storage adapter | skip list, randomized O(log n) | 3h | 8h | ⬜ |
| 03 | SQL **lexer** | finite automaton | 2h | 10h | ⬜ |
| 04 | SQL **parser**: recursive descent, Pratt expressions, AST | trees, recursion, precedence | 4h | 14h | ⬜ |
| 05 | **Catalog**, row and key encoding, **Volcano** executor | iterators, varint, order-preserving keys | 5h | 19h | ⬜ |
| 06 | **Wire protocol**, TCP server, CLI client | length-prefixed framing, concurrency | 4h | 23h | ⬜ |
| | 🏁 **Milestone A**: client-server database, in memory | | | | |
| 07 | **Pager**: 4 KiB slotted pages, free list | on-disk layout, linked list | 4h | 27h | ⬜ |
| 08 | **Buffer pool** with LRU eviction, compared against Clock | hash map + doubly linked list | 3h | 30h | ⬜ |
| 09 | **B+Tree** storage adapter: search, insert with split, range scan, delete without rebalancing | B+Tree, binary search | 6h | 36h | ⬜ |
| | 🏁 **Milestone B**: persistent database | | | | |
| 10 | `ORDER BY` with **external merge sort** | min-heap, k-way merge | 4h | 40h | ⬜ |
| 11 | `JOIN`: nested loop, **hash join**, sort-merge join, with benchmark | hashing, two pointers | 5h | 45h | ⬜ |
| 12 | **Write-ahead log** and crash recovery: CRC32, fsync, checkpoint | append-only log, checksums | 5h | 50h | ⬜ |
| 13 | **Transactions**: `BEGIN` / `COMMIT` / `ROLLBACK`, single writer | atomicity, isolation | 3h | 53h | ⬜ |
| | 🏁 **Milestone C**: ACID database · ✂️ **cut line (interview)** | | | | |
| 14 | **Secondary indexes**: `CREATE INDEX`, index selection | secondary B+Tree | 4h | 57h | ⬜ |
| 15 | **LSM-Tree** storage adapter: memtable, SSTables, bloom filter, compaction | bloom filter, k-way merge | 7h | 64h | ⬜ |

Stretch, in priority order: B+Tree rebalancing on delete → extendible hashing
index (`USING HASH`) → leader-follower replication via WAL shipping → MVCC →
Postgres wire protocol.

## Calendar

| Week | Dates | Phases |
|---|---|---|
| 1 | 01-01 .. 01-07 | 00–04 |
| 2 | 01-08 .. 01-14 | 05–07 (Milestone A ~01-11) |
| 3 | 01-15 .. 01-21 | 08–10 (Milestone B) |
| 4 | 01-22 .. 01-28 | 11–13 (Milestone C) |
| — | 01-29 .. 01-31 | review phase docs, mock interviews |

## Review routine

Spaced repetition keeps early phases fresh until the interview.

- **Daily, 10–15 min:** review the Anki deck. Rebuild it with `make cards` and
  import `dist/hound-anki.txt` (File → Import); re-importing updates existing
  cards by id instead of duplicating them.
- **Weekly, Sunday, 20 min:** explain out loud, in English, the "Interview
  angle" of each phase finished that week. Anki trains recall; speaking trains
  explanation, which is what the interview tests.
- **01-29 .. 01-31:** filter the deck by `hound::interview` and `hound::big-o`.

## Open questions

Decided at the kickoff of the phase named, then moved to the decision log.

- **Catalog value format** (Phase 05): store each table's `CREATE TABLE`
  text and re-parse it on startup (SQLite style), or store the catalog as
  system tables in Hound's own row format (PostgreSQL style). Options and
  trade-offs in `ARCHITECTURE.md`, "How catalog values are encoded".
- **Row layout** (Phase 05): one key-value pair per row, the plan, or one
  pair per column. See `ARCHITECTURE.md`, "Rows are whole values".
- **Catalog cache and ids** (Phase 05): start without the cache, reading
  catalog entries from storage on every statement, benchmark it, then add the
  in-memory map and measure the gain (naive first, then optimize). Allocate
  table and index ids from a counter that only grows, so ids are never
  reused. See `ARCHITECTURE.md`, "The catalog cache".

## Decision log

Settled with the user on 2027-01-01. Reopen only by explicit decision.

- **Goal.** The project teaches the data structures and algorithms inside a
  database, plus the system design around them; every phase is chosen for that.
- **Architecture.** Hexagonal: the storage port is an ordered key-value
  interface (`Get`, `Put`, `Delete`, range `Scan`). The relational layer encodes
  rows as `tableID | primaryKey → row`, as CockroachDB, TiDB and MyRocks do.
  Adapters: skip list (memory), B+Tree (disk, primary), LSM-Tree. One contract
  test suite runs against every adapter.
- **Table model.** The B+Tree is clustered (rows live in leaves, keyed by
  primary key), like SQLite and InnoDB. Postgres's heap-plus-index model is
  covered in docs as a comparison only.
- **Durability.** Write-ahead log with crash recovery; transactions allow one
  writer at a time. MVCC is stretch.
- **SQL subset.** Types `INTEGER` (int64), `TEXT`, `BOOLEAN`, `NULL`.
  Statements `CREATE TABLE` (single-column primary key required), `DROP TABLE`,
  `INSERT`, `SELECT` with `WHERE` (`= != < <= > >=`, `AND` / `OR` / `NOT`),
  `ORDER BY`, `LIMIT`, `JOIN`, `UPDATE`, `DELETE`, `CREATE INDEX`. No query
  optimizer beyond index selection.
- **Execution.** Client-server from Milestone A on: own length-prefixed binary
  protocol, `houndd` server, `hound` CLI client. One goroutine per connection;
  a global `sync.RWMutex` where reads take `RLock` per statement and a write
  transaction holds `Lock` from `BEGIN` to `COMMIT`.
- **B+Tree delete.** Removes keys without merging underfull nodes; rebalancing
  is stretch, and the trade-off is explained in the phase doc.
- **Debug KV CLI.** The production `hound` binary is only a client: it
  speaks SQL to `houndd` over the network and never opens a data file. For
  testing the storage engine by hand before SQL exists, Phase 01 adds a `kv`
  subcommand (`hound kv put|get|del|scan`) compiled only with the build tag
  `dev` (`make dev`). It opens the naive store's file directly, embedded
  style, so it lets you watch the log grow, see tombstones and reproduce a
  torn write; later it shows the keys a SQL statement produced. Keeping it
  out of production builds means the binary users run has no back door
  around the server, with no discipline required. The cost, code that the
  default build never compiles, is covered by `make check` also linting,
  building and testing with `-tags dev`. It must never point at a file a
  running `houndd` owns: that is the lost update from Phase 00. Costs 1h,
  added to Phase 01.
- **Dependencies.** Standard library only, with the structures under study
  hand-rolled (see `AGENTS.md`).
- **Prior art.** The user's `aurora` compiler is read as reference only; its
  module pulls third-party dependencies, so nothing is imported.
- **Docs.** English, one file per phase under `docs/phases/`, from the template,
  each ending with an interview angle.
- **Naive store as an adapter.** Phase 00's naive file store implements the
  storage port, so the same benchmark later compares naive, skip list and
  B+Tree and shows O(n) against O(log n) in numbers. This pulls the port from
  Phase 01 into Phase 00.
- **Package layout.** Packages are named for what they provide (`storage`,
  with adapters as subpackages), not for their layer. `docs/ARCHITECTURE.md`
  is the living description of the structure, updated in the same commit as
  any structural change.
- **Jobs.** A `Makefile` is the entry point for build, test, bench and the
  commit gate (`make check`).
- **Lint.** golangci-lint v2 runs in the gate, chiefly for `errcheck`: in a
  database an ignored `Close` or `Sync` error is silent data loss. It is a
  development tool, not a dependency: the `Makefile` installs a pinned version
  into `.bin/`, with the version in the file name so a bump reinstalls. This
  refines the pattern from the user's `aurora` Makefile, which checks only
  that the binary exists.
- **CI.** GitHub Actions runs `make check` on every pull request, whatever its
  base, so each step of a stack gets its own result and uses the same pinned
  linter as a laptop.
- **Review.** Flashcards live in the repository as one TSV per phase, added
  with each step PR, and `make cards` turns them into an Anki import file with
  stable ids. Chosen over writing our own spaced-repetition tool, which would
  compete with the database for the time budget; it stays a possible
  post-interview stretch (SM-2 scheduling with a min-heap of due dates).
- **Git.** Each phase is split into steps of one concept each (~400 changed
  lines at most, tests excluded). Each step is a stacked PR whose body is study
  material; the user merges bottom-up with merge commits. An annotated tag
  `phase-NN` marks each finished phase. Chosen over one PR per phase, which
  would make large phases (B+Tree, LSM) too big to study in one sitting.
