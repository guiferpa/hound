# Hound

A relational database written from scratch in Go, built to learn how databases
work under the hood: storage engines, indexes, query execution, durability and
the data structures and algorithms behind each of them.

- Plan and design decisions: [`docs/ROADMAP.md`](docs/ROADMAP.md)
- Structure and package map: [`docs/ARCHITECTURE.md`](docs/ARCHITECTURE.md)
- Progress, step by step, with every pull request: [`docs/PROGRESS.md`](docs/PROGRESS.md)
- Flashcards for spaced-repetition review, importable into Anki: [`docs/cards/`](docs/cards/) (`make cards`)
- One explainer per phase: [`docs/phases/`](docs/phases/)
- Working rules for contributors and agents: [`AGENTS.md`](AGENTS.md)

## Why a database, and not just a file?

Writing records to a file works until it doesn't. A plain file gives you bytes
on disk and nothing else, so every guarantee an application needs has to be
built on top:

- **Finding data fast.** Without an index, every lookup reads the whole file:
  O(n). Databases keep sorted structures (B+Trees, LSM-Trees) that answer in
  O(log n).
- **Surviving crashes.** A power loss halfway through a write leaves a torn,
  half-written record. Databases write intent to a log first and replay it on
  restart, so a change happens entirely or not at all.
- **Many users at once.** Two processes appending to the same file interleave
  their bytes. Databases serialize or isolate concurrent work so each client
  sees a consistent state.
- **Changing data in place.** Updating or deleting a record in the middle of a
  file means rewriting everything after it. Databases organize data in
  fixed-size pages that can be rewritten independently.
- **Asking questions.** Every new question of a file needs new code. Databases
  offer a declarative language (SQL) and plan how to answer it.

Phase 00 makes these failures concrete: it builds the naive file-backed store
and writes tests that expose each one. Every later phase answers one of them.
