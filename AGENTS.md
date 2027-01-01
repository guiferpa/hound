# AGENTS.md

Hound is a relational database built from scratch in Go as a **study vehicle**:
every phase exists to teach the data structures, algorithms and system design
behind real databases. Working software matters; understanding matters more.

Read [`docs/ROADMAP.md`](docs/ROADMAP.md) before starting or planning any phase:
it holds the phase list, the cut line, and the log of settled design decisions.

## Language

- Talk to the user in **Portuguese**.
- Write everything that lands in the repository in **English**: code, comments,
  docs, commit messages, tags.

## Phases

All work happens inside a numbered phase from the roadmap. A phase runs in this
order:

1. **Kickoff.** Present the phase to the user: the problem it solves, the
   concepts and data structures involved, and the planned commits. Wait for the
   user's go-ahead before writing code.
2. **Build.** Implement in small commits. Each commit passes the gate (below)
   and leaves the database working end to end.
3. **Document.** Write `docs/phases/NN-slug.md` from
   [`docs/phases/TEMPLATE.md`](docs/phases/TEMPLATE.md). Every section filled;
   every data structure gets its Big-O table.
4. **Close.** In the phase's final commit, mark the phase done in
   `docs/ROADMAP.md`. Then create an annotated tag `phase-NN`.

A phase is done when its roadmap deliverable works, its tests cover the new
behaviour, its doc is complete, and the tag exists.

Changing scope (adding, dropping, reordering phases) is the user's decision:
propose it, then record the outcome in the roadmap's decision log.

## The gate

Every commit passes all of these, run from the repository root:

```sh
gofmt -l .            # prints nothing
go build ./...
go vet ./...
go test -race ./...
```

A commit that leaves the tree failing any of them gets fixed before the next
commit, never stacked on.

## Commits

- One logical change per commit, small enough to explain in the body.
- Title: `<area>: <imperative summary>`, at most 72 characters, no trailing
  period. `<area>` is the package or topic touched (`btree`, `wire`, `docs`).
- Blank line, then a body wrapped at 72 columns explaining **what** changed and
  **why**, including the trade-off taken when one exists.
- Trailer `Phase: NN` naming the roadmap phase.
- Commit on `main`. Push only when the user asks.

```
btree: split leaf nodes on overflow

When an insert overflows a leaf page, move the upper half of its cells
to a freshly allocated sibling and push the sibling's first key into the
parent. Splitting at the midpoint keeps both pages at least half full,
which bounds tree height at O(log n).

Phase: 09
```

## Dependencies

Production and test code use the Go standard library only; `go.mod` carries no
`require` block. Hound exists so we write the database machinery ourselves.

Within the stdlib, the structures under study are **hand-rolled**:

- Write our own heap, linked list, skip list, bloom filter, LRU and sorting in
  production code, in place of `container/heap`, `container/list`, `sort` and
  `slices.Sort`.
- Tests may use those stdlib versions as an **oracle** to check ours.
- Primitives stay available: `os`, `io`, `bufio`, `net`, `sync`,
  `encoding/binary`, `hash/crc32`, `hash/fnv`, `testing`, and the like.

When a library seems worth it, ask the user; an approved exception gets recorded
in the roadmap's decision log.

## Prior art

The user's compiler project at `../aurora` has a lexer and parser worth reading
for patterns. Read it as reference only: Hound imports nothing from it and
copies no code.
