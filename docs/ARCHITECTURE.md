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
- Test code is exempt: a port's examples and contract tests may import
  adapters to run against a real engine.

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
| `internal/storage/storagetest` | Contract test suite every adapter must pass | ✅ Phase 01 |
| `cmd/houndd` | Server binary; composition root | ⬜ Phase 01 |
| `cmd/hound` | CLI client: speaks SQL to `houndd`, never opens a data file. Dev builds only (`-tags dev`) add `hound kv`, which opens a storage adapter directly for debugging | ⬜ Phase 01 |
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

Defined in [`internal/storage/storage.go`](../internal/storage/storage.go),
with runnable examples in
[`internal/storage/example_test.go`](../internal/storage/example_test.go)
that `make check` executes, so they cannot drift from the code.

Rules that hold for every operation:

- Keys and values are opaque bytes; keys are ordered by `bytes.Compare`.
- Keys are non-empty (`ErrEmptyKey` otherwise), so a `nil` bound in `Scan`
  can mean unbounded.
- After `Close`, every call returns `ErrClosed`.
- Engines are safe for concurrent use and copy slices across the boundary in
  both directions, so caller and engine never share a buffer.

Why ordered key-value and not something richer: it is the narrowest interface
every planned engine can implement, and ordering is all the relational layer
needs to lay out tables and indexes as key ranges. CockroachDB, TiDB and
MyRocks layer SQL over a key-value store the same way.

### Get: point lookup

`Get(key) → (value, error)` returns the live value of **one exact key**, or
`ErrNotFound`.

```go
value, err := engine.Get([]byte{0x07, 0x01})   // users, id 1
if errors.Is(err, storage.ErrNotFound) { ... }  // no such row
```

The relational layer uses it for `WHERE id = 1` on a primary key, and for the
second half of an index lookup: the index yields a primary key, `Get` fetches
the row.

### Put: insert or replace

`Put(key, value) → error` stores `value` under `key`. There is no separate
insert and update: a new key is inserted, an existing key has its value
replaced entirely. An empty value is a real value, distinct from a missing
key. `INSERT` and `UPDATE` both become `Put`, and an `UPDATE` puts the whole
re-encoded row (see "Rows are whole values").

### Delete: remove a key

`Delete(key) → error` removes `key`. Deleting a key that is not there
succeeds, which makes `Delete` **idempotent**: retrying it after a timeout or
a crash is always safe. How the removal happens is the adapter's business: the
naive store and the LSM-Tree append a tombstone, the skip list and the B+Tree
unlink the entry.

### Scan: range query

`Scan(start, end) → (Iterator, error)` returns the live keys `k` with
`start <= k < end`, in ascending order, regardless of the order they were
written in.

```go
it, err := engine.Scan([]byte{0x07}, []byte{0x08})  // every key starting with 07
if err != nil { ... }
defer it.Close()
for it.Next() {
	use(it.Key(), it.Value())
}
if err := it.Err(); err != nil { ... }
```

- **Half-open** `[start, end)`: adjacent ranges such as `[a, b)` and `[b, c)`
  neither overlap nor leave a gap, and `start == end` is an empty range.
- **`nil` bounds** are open: `Scan(nil, nil)` reads the whole keyspace.
- **Prefix scan**: every key starting with `p` is `[p, p with its last byte
  incremented)`. A whole table is `Scan(07, 08)`; the whole catalog is
  `Scan(00, 01)`.
- **Iterator, not a slice**: results stream one pair at a time in O(1) extra
  memory, and the caller can stop early, as `LIMIT` does, without the engine
  reading the rest. `Key` and `Value` are valid until the next `Next`; copy
  them to keep them.

The relational layer uses `Scan` for full table scans, primary key ranges
(`WHERE id BETWEEN 10 AND 20`), index lookups (`WHERE age = 30` scans the
index prefix for that age), and loading the catalog at startup.

### Why Get is not just a Scan

`Get(k)` returns the same answer as scanning `[k, k followed by a 00 byte)`,
the smallest range holding only `k`. It stays a separate operation because
engines can answer a single exact key much faster than a range:

- No iterator to allocate, position and close.
- A hash index can serve `Get` in O(1) but cannot serve `Scan` at all, since
  hashing destroys order.
- An LSM-Tree checks a **bloom filter** before reading each on-disk file: the
  filter can prove a key is absent, skipping the file. That works for one
  exact key, not for a range.

### Close

`Close() → error` releases files and memory. It is not idempotent: a second
call returns `ErrClosed`, like every other call after the first.

### Cost per adapter

The same port, very different costs. n is the number of keys (for the naive
store, the number of lines ever written), k the number of keys a scan
returns. Only the naive store exists today; the rest is the plan.

| Operation | naive (00) | skip list (02) | B+Tree (09) | LSM-Tree (15) |
|---|---|---|---|---|
| `Get` | O(n) | O(log n) expected | O(log n) | O(log n) per level, bloom filters skip most files |
| `Put` | O(1) | O(log n) expected | O(log n) | O(log n) into memory, compaction amortized |
| `Delete` | O(1) | O(log n) expected | O(log n) | O(log n), a tombstone |
| `Scan` | O(n + k²) | O(log n + k) | O(log n + k) | O(log n + k), merging levels |

The naive store's numbers are what every later engine is measured against.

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
catalog share a single ordered keyspace and are told apart by key **prefix**.

In the notation below, `|` separates the **parts of one key**; it never
separates two keys. The key is the whole byte string:

- `0|users` is the key `00 7573657273` ("users" after the byte `00`).
- `0|users_age` is the key `00 7573657273 5f616765`.

They are two different keys that happen to **start** the same way, like the
phone numbers (11) 9999-0001 and (11) 9999-0002, or the paths
`/catalog/users` and `/catalog/users_age`. Uniqueness applies to the whole
key. The shared prefix is the point: every key starting with `0` sorts
together, so `Scan(0, 1)` returns the entire catalog.

### Walkthrough: from SQL to persisted state

Conventions for this example:

- `00` is the catalog's reserved prefix. Table `users` gets id `07` and index
  `users_age` gets id `08`; the numbers are arbitrary, picked so they do not
  look like primary key values.
- Keys are always bytes, so they are shown as bytes, in hex, with a
  human translation in parentheses. The space between groups marks the parts
  of the key for reading only; on disk the bytes are contiguous.
- Text becomes its ASCII bytes (`users` is `7573657273`). Integers take 8
  bytes big-endian with the sign bit flipped, so `1` is `8000000000000001`:
  the order-preserving encoding described below.
- Values are shown readable; on disk they are bytes too.
- Tables list the keyspace in key order, which is byte order.

The exact encoding is settled in Phase 05; this one is illustrative.

**1.** `CREATE TABLE users (id INTEGER PRIMARY KEY, name TEXT, age INTEGER);`

Storage: `Put(00 7573657273, schema)`.

| Key | Value |
|---|---|
| `00 7573657273` (catalog, "users") | `{id: 7, columns: id INT PK, name TEXT, age INT}` |

**2.** `INSERT INTO users VALUES (1, 'ana', 30), (2, 'bia', 25);`

Storage:

- `Put(07 8000000000000001, ('ana', 30))`
- `Put(07 8000000000000002, ('bia', 25))`

The primary key lives in the key, so the value holds only the other columns.

| Key | Value |
|---|---|
| `00 7573657273` (catalog, "users") | `{id: 7, columns: ...}` |
| `07 8000000000000001` (users, id 1) | `('ana', 30)` |
| `07 8000000000000002` (users, id 2) | `('bia', 25)` |

**3.** `CREATE INDEX users_age ON users (age);`

Storage:

- `Put(00 7573657273 5f616765, definition)`
- `Scan(07, 08)` reads every row of the table, then one index entry per row:
- `Put(08 8000000000000019 8000000000000002, ∅)`
- `Put(08 800000000000001e 8000000000000001, ∅)`

| Key | Value |
|---|---|
| `00 7573657273` (catalog, "users") | `{id: 7, columns: ...}` |
| `00 7573657273 5f616765` (catalog, "users_age") | `{id: 8, on: users(age)}` |
| `07 8000000000000001` (users, id 1) | `('ana', 30)` |
| `07 8000000000000002` (users, id 2) | `('bia', 25)` |
| `08 8000000000000019 8000000000000002` (index, age 25 → id 2) | ∅ |
| `08 800000000000001e 8000000000000001` (index, age 30 → id 1) | ∅ |

Index entries sort by age (25 before 30), not by id: that is what makes
`WHERE age = 30` a short range scan. `00 7573657273` sorts before
`00 7573657273 5f616765` because a key sorts before every longer key it is a
prefix of.

**4.** `UPDATE users SET age = 31 WHERE id = 1;`

One statement, three storage operations, because the index must follow the
row:

- `Put(07 8000000000000001, ('ana', 31))`
- `Delete(08 800000000000001e 8000000000000001)`
- `Put(08 800000000000001f 8000000000000001, ∅)`

| Key | Value |
|---|---|
| `00 7573657273` (catalog, "users") | `{id: 7, columns: ...}` |
| `00 7573657273 5f616765` (catalog, "users_age") | `{id: 8, on: users(age)}` |
| `07 8000000000000001` (users, id 1) | `('ana', 31)` |
| `07 8000000000000002` (users, id 2) | `('bia', 25)` |
| `08 8000000000000019 8000000000000002` (index, age 25 → id 2) | ∅ |
| `08 800000000000001f 8000000000000001` (index, age 31 → id 1) | ∅ |

A crash between the `Delete` and the `Put` leaves the index disagreeing with
the table: the atomicity problem Phase 00 demonstrates and Phase 13 solves.

**5.** `DELETE FROM users WHERE id = 2;`

Storage:

- `Delete(07 8000000000000002)`
- `Delete(08 8000000000000019 8000000000000002)`

**6.** `CREATE TABLE orders (id INTEGER PRIMARY KEY, item TEXT);`

Storage: `Put(00 6f7264657273, schema)`, with table id `9`. The final keyspace:

| Key | Value |
|---|---|
| `00 6f7264657273` (catalog, "orders") | `{id: 9, columns: id INT PK, item TEXT}` |
| `00 7573657273` (catalog, "users") | `{id: 7, columns: ...}` |
| `00 7573657273 5f616765` (catalog, "users_age") | `{id: 8, on: users(age)}` |
| `07 8000000000000001` (users, id 1) | `('ana', 31)` |
| `08 800000000000001f 8000000000000001` (index, age 31 → id 1) | ∅ |

`orders` sorts before `users` in the catalog because `6f` ("o") is less than
`75` ("u").

#### What the naive store keeps on disk

The keyspace above is what the database **sees**. The naive store's file is
append-only, so it keeps the whole **history**, overwritten and deleted keys
included:

```
PUT 007573657273 <schema of users>
PUT 078000000000000001 <('ana', 30)>
PUT 078000000000000002 <('bia', 25)>
PUT 0075736572735f616765 <definition of users_age>
PUT 0880000000000000198000000000000002 <∅>
PUT 08800000000000001e8000000000000001 <∅>
PUT 078000000000000001 <('ana', 31)>       overwrites line 2
DEL 08800000000000001e8000000000000001     tombstone
PUT 08800000000000001f8000000000000001 <∅>
DEL 078000000000000002                     tombstone
DEL 0880000000000000198000000000000002     tombstone
PUT 006f7264657273 <schema of orders>
```

Twelve lines on disk for five live keys. `SELECT * FROM users WHERE id = 1`
becomes `Get(7|1)`, which reads all twelve lines and keeps the last match,
line 7: `('ana', 31)`.

### Rows are whole values

**One row is one key-value pair.** The key is the table id plus the primary
key; the value is the whole row, every other column encoded together:

```
key    07 8000000000000001     (users, id 1)
value  ('ana', 31)             (name and age, packed into one byte string)
```

The storage engine never sees columns. To it the value is opaque bytes, so it
cannot change one column inside a value; only the relational layer above the
port knows where `age` sits. Every statement therefore writes whole pairs:

| SQL | Storage call | What the naive log appends |
|---|---|---|
| `INSERT INTO users VALUES (3, 'carla', 40)` | `Put` of a new key | `PUT 07 8000000000000003 ('carla', 40)` |
| `UPDATE users SET age = 32 WHERE id = 1` | `Put` of an existing key | `PUT 07 8000000000000001 ('ana', 32)` |
| `DELETE FROM users WHERE id = 1` | `Delete` | `DEL 07 8000000000000001` |

#### An UPDATE rewrites the whole row

Changing one column is a read-modify-write of the entire row:

```
Relational layer                                Storage engine (naive)
────────────────                                ──────────────────────
1. Get(07 8000000000000001)          ─────────▶  replays the file
                                     ◀─────────  bytes of ('ana', 31)
2. Decode with the table's columns   →  name='ana', age=31
3. Change age in memory              →  name='ana', age=32
4. Re-encode the whole row           →  bytes of ('ana', 32)
5. Put(07 8000000000000001, bytes)   ─────────▶  appends PUT 07 8000000000000001 ('ana', 32)
```

The appended line carries the name too, not just `age = 32`. Each update adds
a complete new **version** of the row, and last-write-wins picks the current
one:

```
PUT 07 8000000000000001 ('ana', 30)     version 1
PUT 07 8000000000000003 ('carla', 40)
PUT 07 8000000000000001 ('ana', 31)     version 2
PUT 07 8000000000000001 ('ana', 32)     version 3  ← what Get returns
```

#### One file, every table interleaved

Append-only is a property of the naive store (and of logs like the WAL and
the LSM-Tree's commit log), not of the port: the B+Tree rewrites pages in
place. Nor is the naive file split by table. It is one file in arrival order,
with catalog entries, rows of every table and index entries mixed together:

```
PUT 00 7573657273 …          catalog
PUT 07 8000000000000001 …    users
PUT 00 6f7264657273 …        catalog
PUT 09 8000000000000064 …    orders
PUT 07 8000000000000002 …    users again
```

Only the key prefix says which table a line belongs to. Rows of `users` are
grouped together only in the logical view, once keys are sorted.

#### The alternative: one pair per column

Some systems give every column its own key, so a row is several pairs:

```
07 8000000000000001 01 → 'ana'      (users, id 1, column name)
07 8000000000000001 02 → 32         (users, id 1, column age)
```

| Layout | `UPDATE users SET age = 32` writes | Reading a whole row | Used by |
|---|---|---|---|
| One pair per row | the whole row `('ana', 32)` | one `Get` | SQLite, InnoDB, Hound |
| One pair per column | only the cell `32` | a `Scan` over the row's columns | Bigtable, HBase, Cassandra; CockroachDB column families |

Rows read whole favour one pair per row; columns updated independently, or
very wide rows, favour one pair per column. Hound plans one pair per row,
confirmed with the row encoding in Phase 05.

### Queries become key-value operations

In the shorthand used here, `7|2` stands for the bytes `07 8000000000000002`.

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
database finds it without consulting anything: `Scan(00, 01)` reads every
table definition and rebuilds the name → id map. SQLite solves the same
chicken-and-egg problem by keeping `sqlite_schema` at page 1 of the file;
PostgreSQL gives its catalog tables fixed OIDs known at compile time.

### The catalog cache

Data lives in two places, and the difference matters here:

- **Disk**, the file: permanent, and the source of truth. The key-value
  pairs, catalog entries included, live here (for the naive store, in
  `naive.log`).
- **RAM**, the variables of the running server: temporary, gone when the
  process exits.

The catalog cache is a plain Go map in RAM, holding a copy of the catalog
entries. It is not stored in the file and is not part of the key-value store:

```go
type tableInfo struct {
	id      byte     // 0x07
	columns []string // [id name age]
}

var catalog map[string]tableInfo // "users" → {0x07, [id name age]}
```

Only the catalog is copied. Table rows stay on disk.

#### Filling it at startup

Right after opening the storage engine, before accepting a connection, the
server scans the catalog prefix and fills the map:

```go
func loadCatalog(engine storage.Engine) (map[string]tableInfo, error) {
	catalog := map[string]tableInfo{}
	it, err := engine.Scan([]byte{0x00}, []byte{0x01}) // every key starting with 00
	if err != nil {
		return nil, err
	}
	defer it.Close()
	for it.Next() {
		name := string(it.Key()[1:])          // drop the 00 prefix: "users"
		info, err := decodeSchema(it.Value()) // bytes → {id, columns}
		if err != nil {
			return nil, err
		}
		catalog[name] = info
	}
	return catalog, it.Err()
}
```

On the twelve-line `naive.log` from the walkthrough, `Scan(00, 01)`:

1. Replays the whole file into its live state, applying last-write-wins and
   tombstones.
2. Keeps only keys in `[00, 01)`: `00 6f7264657273` ("orders"),
   `00 7573657273` ("users") and `00 7573657273 5f616765` ("users_age"). Row
   keys (`07…`) and index keys (`08…`) are dropped.
3. Returns those three pairs in key order.

The map ends up holding `orders → 09`, `users → 07` and `users_age → 08`. A
dropped table never reaches the loop, because its catalog key carries a
tombstone; an empty file yields an empty map.

That scan read all twelve lines to find three entries, which is the naive
store's cost. A B+Tree jumps straight to the start of the `00` range and reads
only the catalog: O(log n + k) for k tables. The reserved prefix plus ordered
keys is what makes that possible.

#### Translating a name on every statement

`SELECT * FROM users WHERE id = 1`:

```
1. Parse         table "users", id = 1
2. Catalog map   catalog["users"] → {id: 07, columns: [id name age]}   RAM
3. Build key     07 + encode(1)   → 07 8000000000000001
4. Storage       engine.Get(07 8000000000000001)                       disk
5. Decode        value + columns  → id=1, name='ana', age=31
```

Step 2 is the translation from name to id, resolved once per statement while
it is planned (*binding*), never once per row. Only step 4 touches storage.

Without the cache, step 2 would become `engine.Get(00 7573657273)` plus a
decode: still correct, just slower (a whole-file read per statement in the
naive store, O(log n) in a B+Tree). The cache is purely an optimization.

#### Keeping it right: invalidation

Every DDL statement writes the catalog keys in storage and updates the map in
the same step. Any DDL changes what the map holds, not only a rename, and a
stale copy breaks things in different ways:

| DDL the cache missed | Consequence of the stale copy |
|---|---|
| `CREATE INDEX` | Inserts skip the new index, so index lookups silently miss rows |
| `ALTER TABLE ... ADD COLUMN` | Rows are written or decoded with the wrong column list |
| `DROP TABLE` then `CREATE TABLE` reusing the id | Rows of the old table land inside the new one |
| `CREATE TABLE` | A spurious "table not found" |
| `RENAME TABLE` | The old name still resolves; no data is affected |

Hound runs as one server process that owns the map, so updating it alongside
every DDL is enough. Systems where many processes share the data need more:
PostgreSQL broadcasts invalidation messages to every backend's *relcache* and
*syscache*, and SQLite keeps a **schema cookie**, a counter in the file header
that every DDL bumps and every connection checks before each statement.

Two design rules fall out of this table:

- **Keys use ids, never names.** Renaming `users` rewrites one catalog entry;
  the rows under `07` stay untouched. Keying by name would mean rewriting
  every row and index entry of the table. Filesystems separate inodes from
  file names for the same reason.
- **Ids are never reused.** Then a stale reference points at a table that no
  longer exists, a visible error, instead of at a different table, silent
  corruption. PostgreSQL OIDs and CockroachDB descriptor ids are allocated
  the same way.

### How catalog values are encoded (open)

The walkthrough shows schema values as `{id: 7, columns: ...}` for
readability only; their format is decided at the Phase 05 kickoff. JSON is
unusual for a relational catalog: it lacks exact 64-bit integers and strong
types, costs parsing and space, and has no schema of its own. Real systems
reuse their own machinery instead:

| System | Catalog storage |
|---|---|
| PostgreSQL | Ordinary tables (`pg_class`, `pg_attribute`) in the normal row format; `SELECT * FROM pg_class` works |
| SQLite | The original `CREATE TABLE` text in `sqlite_schema`, re-parsed on open |
| MySQL 8 | A data dictionary in InnoDB tables (`.frm` files before 8.0) |
| CockroachDB | Protobuf-encoded descriptors in a system table |

The two candidates for Hound:

- **SQLite style:** store the `CREATE TABLE` text and re-parse it at startup
  with Hound's own parser (Phase 04). Simple and readable on disk.
- **PostgreSQL style:** catalog tables (`hound_tables`, `hound_columns`)
  encoded with Hound's own row format (Phase 05), queryable with plain SQL;
  only the catalog tables' own schema is hard-coded, to bootstrap.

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

The port's doc comments are the contract, and `internal/storage/storagetest`
turns each promise into a test. An adapter is done when it passes that suite;
nothing else in the tree needs to know it exists.

1. Create `internal/storage/<name>` with a type that implements
   `storage.Engine`, and assert it at compile time:

   ```go
   var _ storage.Engine = (*Tree)(nil)
   ```

2. Run the contract suite from the adapter's own tests. The opener returns a
   fresh, empty engine; the suite closes it:

   ```go
   func TestContract(t *testing.T) {
   	storagetest.Run(t, func(t *testing.T) storage.Engine {
   		return New()
   	})
   }
   ```

3. Test what only this adapter has in its own package: its on-disk format,
   surviving a reopen (an in-memory engine cannot), node splits, its own
   failure modes.
4. Add it to the benchmarks that compare engines.
5. Add a row to the package map above.

### What belongs in the suite

Only what the port promises. A test goes into `storagetest` when every
adapter, present or future, must pass it. Otherwise it stays with the adapter:

| Behaviour | Where | Why |
|---|---|---|
| `Scan` returns keys in order, half-open range | suite | the port promises it |
| `Delete` of a missing key succeeds | suite | the port promises it |
| Engine agrees with a Go map over random operations | suite | the model: the port's semantics, executable |
| Iterators see a snapshot | naive | the port does not promise it; a B+Tree iterator may see later writes |
| Data survives closing and reopening | naive | the skip list lives in memory |
| A torn line makes reads fail | naive | a failure to remove, not a promise |

When a later phase fixes a Phase 00 failure, its test moves into the suite with
the opposite assertion, and every adapter from then on must pass it.

The last test in the suite, `MatchesModel`, is a **model-based test**. It
applies 400 random `Put`/`Delete`/`Get`/`Scan` calls, from a fixed seed, to
the engine and to a plain Go map (the **model**), and compares them after every
step. The map is obviously correct, so any disagreement is an engine bug.
Tables of hand-picked cases catch the bugs you thought of; the model catches
the ones you did not, such as an off-by-one at a range bound after a delete.
