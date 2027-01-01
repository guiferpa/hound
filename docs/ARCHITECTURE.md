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

## Adding a storage adapter

1. Create `internal/storage/<name>` implementing `storage.Engine`.
2. Run the contract suite from `internal/storage/storagetest` against it
   (available from Phase 01).
3. Add it to the benchmarks that compare engines.
4. Add a row to the package map above.
