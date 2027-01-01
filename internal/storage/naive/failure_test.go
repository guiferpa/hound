package naive

import (
	"bufio"
	"errors"
	"os"
	"strconv"
	"testing"
)

// The tests in this file pass when the naive store FAILS. Each one pins down
// an assumption the store makes, breaks it, and asserts the damage, so the
// damage stays visible until a later phase removes it. When a phase fixes a
// failure, its test moves to the contract suite with the opposite assertion.

// appendRaw writes bytes straight to the log file, bypassing the store, the
// way a crashed or foreign process would leave them.
func appendRaw(t *testing.T, path string, b []byte) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write(b); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

func reopen(t *testing.T, s *Store, path string) *Store {
	t.Helper()
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func countLines(t *testing.T, path string) int {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	n := 0
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		n++
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	return n
}

// Assumption: the process never crashes mid-write.
//
// A crash halfway through write(2) leaves the first bytes of a line with no
// newline. The store cannot tell a torn tail from corruption, so every read
// fails, even of keys written long before the crash. Worse, the next append
// glues itself onto the torn fragment, so writes made after the restart are
// lost too. Fixed in Phase 12: checksummed WAL records, and recovery that
// truncates the torn tail.
func TestFailureTornWrite(t *testing.T) {
	s, path := openTemp(t)
	mustPut(t, s, "a", "1")

	line := record{op: opPut, key: []byte("b"), value: []byte("2")}.encode()
	appendRaw(t, path, line[:len(line)/2]) // the crash: half a line, no '\n'

	s = reopen(t, s, path)
	if _, err := s.Get([]byte("a")); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("Get(a) after torn write: err = %v, want ErrCorrupt", err)
	}

	// The restarted process keeps writing; its line merges with the fragment.
	mustPut(t, s, "c", "3")
	if _, err := s.Get([]byte("c")); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("Get(c) written after restart: err = %v, want ErrCorrupt", err)
	}
	if _, err := s.Scan(nil, nil); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("Scan after torn write: err = %v, want ErrCorrupt", err)
	}
}

// Assumption: related writes never get split apart.
//
// A transfer of 30 from account a to account b is two Puts. A crash between
// them leaves a debited and b never credited: 30 vanish. Each Put is fine on
// its own; what is missing is atomicity, all of the writes or none. Fixed in
// Phase 12 (WAL) and Phase 13 (transactions with COMMIT).
func TestFailureNoAtomicity(t *testing.T) {
	s, path := openTemp(t)
	mustPut(t, s, "a", "100")
	mustPut(t, s, "b", "0")

	mustPut(t, s, "a", "70") // debit
	// The crash: the process dies before crediting b.
	s = reopen(t, s, path)

	assertGet(t, s, "a", "70")
	assertGet(t, s, "b", "0")
	// 70 + 0 = 70, not 100: money destroyed, and nothing records why.
}

// Assumption: there is a single writer.
//
// The store's mutex serializes goroutines inside one process, but two
// processes opening the same file each get their own mutex. Two clients
// increment a counter with read-modify-write; the interleaving below, the
// same one a scheduler can produce, loses an increment. Fixed in Phase 06
// (one server process owns the file) and Phase 13 (transactions).
func TestFailureLostUpdate(t *testing.T) {
	s1, path := openTemp(t)
	mustPut(t, s1, "counter", "0")

	s2, err := Open(path) // a second process on the same file
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s2.Close() })

	increment := func(s *Store, read []byte) {
		n, err := strconv.Atoi(string(read))
		if err != nil {
			t.Fatal(err)
		}
		mustPut(t, s, "counter", strconv.Itoa(n+1))
	}

	r1, err := s1.Get([]byte("counter")) // client 1 reads 0
	if err != nil {
		t.Fatal(err)
	}
	r2, err := s2.Get([]byte("counter")) // client 2 reads 0
	if err != nil {
		t.Fatal(err)
	}
	increment(s1, r1) // writes 1
	increment(s2, r2) // writes 1 again

	assertGet(t, s1, "counter", "1") // two increments, one survives
}

// Assumption: disk space is endless.
//
// Overwrites and deletes append; nothing ever removes the lines they make
// obsolete. One live key costs a line per write it ever received, and every
// Get reads all of them. Fixed by updating in place (Phase 09, B+Tree) or by
// compaction (Phase 15, LSM-Tree).
func TestFailureUnboundedGrowth(t *testing.T) {
	s, path := openTemp(t)
	const writes = 1000
	for i := range writes {
		mustPut(t, s, "k", strconv.Itoa(i))
	}
	if err := s.Delete([]byte("k")); err != nil {
		t.Fatal(err)
	}

	assertNotFound(t, s, "k") // zero live keys...
	if got := countLines(t, path); got != writes+1 {
		t.Fatalf("log has %d lines, want %d", got, writes+1) // ...1001 lines
	}
}
