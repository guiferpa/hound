# Architecture

Hound is organized as **ports and adapters** (hexagonal architecture). The
relational core (SQL, catalog, executor) sits in the middle and knows nothing
about where bytes are stored or how clients reach it. It talks to the outside
world only through **ports**, which are Go interfaces. Concrete
implementations of those ports are **adapters**.

This document describes the structure as it is today, plus the packages the
roadmap has planned. It changes in the same commit as any change to the
package layout or the dependency direction.

## The hexagon

```
      driving adapters                           driven adapters
   (who uses the database)                  (what the database uses)

  ┌─────────────────────┐                  ┌─────────────────────────┐
  │ server (TCP)        │                  │ storage/naive           │
  │ tests, REPL         │                  │ storage/skiplist        │
  └──────────┬──────────┘                  │ storage/btree           │
             │                             │ storage/lsm             │
             ▼                             └────────────▲────────────┘
      ┌─────────────┐    ┌──────────────┐               │
      │ driving     │    │              │    ┌──────────┴──────────┐
      │ port: DB    │───▶│     core     │───▶│ driven port:        │
      │ (Exec SQL)  │    │ sql, catalog │    │ storage.Engine      │
      └─────────────┘    │ exec         │    │ (ordered key-value) │
                         └──────────────┘    └─────────────────────┘
```

- **Driving port**: how the outside drives Hound. A `DB` interface with an
  `Exec(sql)` method, used by the TCP server and by tests.
- **Driven port**: what Hound drives. `storage.Engine`, an ordered key-value
  store. Every storage engine on the roadmap implements it.

## The dependency rule

Imports point inward, toward the ports:

- Adapters import the port they implement.
- The core imports ports, never adapters.
- Only a **composition root** (a `main` package under `cmd/`) imports both and
  wires a concrete adapter into the core.

This is what lets Hound swap a skip list for a B+Tree with a one-line change in
`main`, and run the same test suite against every engine.

## Package map

Packages follow Go's convention of being named for what they provide, not for
the layer they belong to: the port is the `storage` package, and its adapters
are its subpackages.

| Package | Role | Status |
|---|---|---|
| `internal/storage` | Driven port: `Engine`, `Iterator`, shared errors | ✅ Phase 00 |
| `internal/storage/naive` | Adapter: append-only text log, linear scans | ✅ Phase 00 |
| `internal/storage/storagetest` | Contract test suite every adapter must pass | ⬜ Phase 01 |
| `cmd/houndd` | Server binary; composition root | ⬜ Phase 01 |
| `cmd/hound` | CLI client | ⬜ Phase 01 |
| `internal/storage/skiplist` | Adapter: in-memory skip list | ⬜ Phase 02 |
| `internal/sql/lexer`, `parser`, `ast` | SQL front end | ⬜ Phases 03–04 |
| `internal/engine` | Core and driving port (`DB`) | ⬜ Phase 05 |
| `internal/catalog`, `exec`, `encoding` | Schemas, Volcano executor, row and key encoding | ⬜ Phase 05 |
| `internal/wire`, `internal/server` | Binary protocol; TCP driving adapter | ⬜ Phase 06 |
| `internal/pager`, `internal/bufferpool` | Fixed-size pages on disk; page cache | ⬜ Phases 07–08 |
| `internal/storage/btree` | Adapter: clustered B+Tree | ⬜ Phase 09 |
| `internal/ds/heap`, `ds/bloom`, … | Hand-rolled data structures shared across packages | ⬜ as needed |
| `internal/wal` | Write-ahead log and recovery | ⬜ Phase 12 |
| `internal/storage/lsm` | Adapter: LSM-Tree | ⬜ Phase 15 |

Everything lives under `internal/`: Hound is an application, not a library, and
`internal` keeps its packages from being imported by other modules.

## The storage port

Defined in [`internal/storage/storage.go`](../internal/storage/storage.go).
The contract in short:

- Keys and values are opaque bytes; keys are ordered by `bytes.Compare`.
- Keys are non-empty, so a `nil` bound in `Scan` means unbounded.
- `Scan(start, end)` covers the half-open range `[start, end)` in ascending
  order.
- Deleting a missing key succeeds.
- Engines are safe for concurrent use and copy slices across the boundary.

Why ordered key-value and not something richer: it is the narrowest interface
every planned engine can implement, and ordering is all the relational layer
needs to lay out tables and indexes as key ranges. CockroachDB, TiDB and
MyRocks layer SQL over a key-value store the same way.

## From tables to keys

"Relational" describes the **logical** model: tables, rows, columns, SQL.
Physically, almost every relational database stores key → value pairs, and
the relational layer translates between the two. Hound's storage engines never
learn what a table is.

```
┌───────────────────────────────────────────────┐
│ Relational layer                               │  tables, types, schema,
│ SQL → parser → catalog → executor              │  constraints, JOIN, ORDER BY
├───────────────────────────────────────────────┤
│ Encoding                                       │  row ↔ key/value
├───────────────────────────────────────────────┤
│ storage.Engine: Get / Put / Delete / Scan      │  ordered bytes only
└───────────────────────────────────────────────┘
```

### One keyspace, separated by prefixes

There is **one** storage engine holding everything. Tables, indexes and the
catalog share a single ordered keyspace and are told apart by key prefix, the
way folders share one disk. Take this schema:

```sql
CREATE TABLE users (id INTEGER PRIMARY KEY, name TEXT, age INTEGER);
INSERT INTO users VALUES (1, 'ana', 30), (2, 'bia', 25);
CREATE INDEX users_age ON users (age);
```

With `users` assigned table id 7 and `users_age` index id 8, the keyspace
holds:

```
key              value                      what it is
───────────────  ─────────────────────────  ─────────────────────────────
0 | "users"      {id: 7, columns: ...}      catalog entry (prefix 0)
0 | "users_age"  {id: 8, on: users(age)}    catalog entry
7 | 1            ('ana', 30)                row, keyed by primary key
7 | 2            ('bia', 25)                row
8 | 25 | 2       ∅                          index entry: age 25 → pk 2
8 | 30 | 1       ∅                          index entry: age 30 → pk 1
```

The layout is illustrative: the exact byte encoding is settled in Phase 05.

### Queries become key-value operations

| SQL | Storage operations |
|---|---|
| `SELECT * FROM users WHERE id = 2` | `Get(7\|2)` |
| `SELECT * FROM users` | `Scan(7\|, 8\|)`: a table is one contiguous range |
| `... WHERE id BETWEEN 10 AND 20` | `Scan(7\|10, 7\|21)` |
| `... WHERE age = 30` | `Scan(8\|30\|, 8\|31\|)` yields pk 1, then `Get(7\|1)` |
| `DELETE FROM users WHERE id = 1` | `Delete(7\|1)` and `Delete(8\|30\|1)` |

This is why the port must be **ordered**: "every row of table 7" and "ages 25
to 30" only become contiguous ranges when keys are sorted. The lookup through
an index followed by a `Get` on the table is the **double lookup** of
secondary indexes, the same one InnoDB performs.

### The catalog bootstraps itself

Table names live in the **catalog**, which is itself a set of keys in the same
keyspace. Its prefix is a constant compiled into Hound, so on startup the
database finds it without consulting anything: `Scan(0|, 1|)` reads every
table definition and rebuilds the name → id map. SQLite solves the same
chicken-and-egg problem by keeping `sqlite_schema` at page 1 of the file;
PostgreSQL gives its catalog tables fixed OIDs known at compile time.

### Order-preserving encoding

Keys compare byte by byte, so values must be encoded such that byte order
matches value order. The integer `-1` has to encode to bytes that sort before
`1`, which plain two's complement does not give; big-endian with the sign bit
flipped does. Text needs a terminator that sorts before every character, so
`"ab"` sorts before `"abc"` inside a composite key. Designing these encodings
is part of Phase 05.

### Why one keyspace and not one store per table

| | One keyspace (Hound, CockroachDB, SQLite) | One file per table (InnoDB file-per-table, PostgreSQL relation files) |
|---|---|---|
| Transaction over two tables | atomic for free: one store, one log | the files must share and coordinate one log |
| `DROP TABLE` | delete a key range | delete a file, near instant |
| Moving parts | one port, one adapter instance | N files, N handles |

One keyspace keeps Phase 13 (transactions) simple, which is why Hound uses it.

## Adding a storage adapter

1. Create `internal/storage/<name>` implementing `storage.Engine`.
2. Run the contract suite from `internal/storage/storagetest` against it
   (available from Phase 01).
3. Add it to the benchmarks that compare engines.
4. Add a row to the package map above.
