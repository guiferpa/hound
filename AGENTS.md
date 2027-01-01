# AGENTS.md

Hound is a relational database built from scratch in Go as a **study vehicle**:
every phase exists to teach the data structures, algorithms and system design
behind real databases. Working software matters; understanding matters more.

Read [`docs/ROADMAP.md`](docs/ROADMAP.md) before starting or planning any phase:
it holds the phase list, the cut line, and the log of settled design decisions.

## Language

- Talk to the user in **Portuguese**.
- Write everything that lands in the repository in **English**: code, comments,
  docs, commit messages, pull requests, tags.

## Phases

All work happens inside a numbered phase from the roadmap, split into
**steps**. A step teaches one concept and is sized to study in one sitting:
aim for at most ~400 changed lines, tests excluded. Each step is one pull
request (see below). A phase runs in this order:

1. **Kickoff.** Present the phase to the user: the problem it solves, the
   concepts and data structures involved, and its steps with the commits
   planned for each. Wait for the user's go-ahead before writing code.
2. **Build.** Deliver the steps in order, each on its own stacked branch and
   PR. Every commit passes the gate (below) and leaves the database working
   end to end.
3. **Document.** In the phase's last step, write `docs/phases/NN-slug.md` from
   [`docs/phases/TEMPLATE.md`](docs/phases/TEMPLATE.md) and mark the phase done
   in `docs/ROADMAP.md`. Every template section filled; every data structure
   gets its Big-O table.
4. **Close.** After the user merges the phase's last PR, create an annotated
   tag `phase-NN` on that merge commit and push it.

A phase is done when its roadmap deliverable works, its tests cover the new
behaviour, its doc is complete, and the tag exists.

Changing scope (adding, dropping, reordering phases or steps) is the user's
decision: propose it, then record the outcome in the roadmap's decision log.

## Structure

[`docs/ARCHITECTURE.md`](docs/ARCHITECTURE.md) describes the ports-and-adapters
layout, the dependency rule, and the package map. Read it before adding a
package or an import between packages.

The structure evolves with the user's feedback. When feedback changes how the
code is organized (a package moved, split, renamed, or a new dependency
direction), treat it as a structural change:

1. Change the code and `docs/ARCHITECTURE.md` in the same commit, so the doc
   always matches the tree.
2. Record the decision and its reason in the roadmap's decision log.

## The gate

Every commit passes `make check`: golangci-lint (vet, errcheck, staticcheck,
formatting and more, configured in `.golangci.yml`), build, and race-enabled
tests. CI runs the same target on every pull request.
A commit that leaves the tree failing it gets fixed before the next commit,
never stacked on.

The `Makefile` is the entry point for every job: run `make` to list them. When
a new recurring job appears (running the server, a fuzz target), add a target
for it.

## Commits

- One logical change per commit, small enough to explain in the body.
- Title: `<area>: <imperative summary>`, at most 72 characters, no trailing
  period. `<area>` is the package or topic touched (`btree`, `wire`, `docs`).
- Blank line, then a body wrapped at 72 columns explaining **what** changed and
  **why**, including the trade-off taken when one exists.
- Trailer `Phase: NN` naming the roadmap phase.

```
btree: split leaf nodes on overflow

When an insert overflows a leaf page, move the upper half of its cells
to a freshly allocated sibling and push the sibling's first key into the
parent. Splitting at the midpoint keeps both pages at least half full,
which bounds tree height at O(log n).

Phase: 09
```

## Pull requests

Each PR is **study material**: the user follows the project and reviews for
the interview by reading PRs in stack order, so a PR must teach its step to
someone reading it cold.

- **Stack.** One branch per step, named `phase-NN/S-slug`
  (`phase-09/2-leaf-split`), created from the previous step's branch, with the
  PR's base set to that branch. The bottom of the stack targets `main`.
- **Title.** `Phase NN.S: <summary>` (`Phase 09.2: Split leaves on overflow`).
- **Body.** Fill every section of
  [`.github/pull_request_template.md`](.github/pull_request_template.md),
  including links to the previous and next PRs in the stack.
- **Cards.** Every step PR adds 3 to 6 flashcards to its phase's file in
  `docs/cards/` (`NN-slug.tsv`), drawn from its "Check yourself" answers and
  Big-O tables. One fact per card, answer in one or two sentences; ids are
  `hound-NN-SSS`, never reused or renumbered, because Anki updates cards by id.
  Tags: `hound::phase-NN` plus topic tags such as `hound::big-o`,
  `hound::concept`, `hound::interview`.
- **Track.** Right after opening a PR, add its row to
  [`docs/PROGRESS.md`](docs/PROGRESS.md) (step, title, link, live state badge)
  in a commit on the same branch, under the phase's heading.
- **Merge.** The user reviews and merges bottom-up with a merge commit, so every
  commit survives in `main`. Only the user merges; reach `main` through PRs.
- **Restack.** When a lower branch changes, rebase the branches above it with
  `git rebase --update-refs` and force-push them with `--force-with-lease`.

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

Development tools are binaries, never module requirements: the `Makefile`
installs each one, pinned, into `.bin/` on first use (golangci-lint today).

When a library seems worth it, ask the user; an approved exception gets recorded
in the roadmap's decision log.

## Prior art

The user's compiler project at `../aurora` has a lexer and parser worth reading
for patterns. Read it as reference only: Hound imports nothing from it and
copies no code.
