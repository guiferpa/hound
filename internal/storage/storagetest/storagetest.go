// Package storagetest is the contract test suite for the storage port.
//
// The port's doc comments say what every Engine promises; this suite turns
// each promise into a test. An adapter proves it honours the contract with
// one call from its own tests:
//
//	func TestContract(t *testing.T) {
//		storagetest.Run(t, func(t *testing.T) storage.Engine {
//			return openMyEngine(t)
//		})
//	}
//
// Because every adapter runs the same suite, swapping one engine for another
// (the naive log for a B+Tree) cannot change behaviour the relational layer
// relies on. Only what the port promises belongs here: behaviour one adapter
// happens to have, such as the naive store's snapshot iterators or surviving
// a reopen, stays in that adapter's own tests.
//
// The package follows the standard library's testing/fstest: test support
// code in a regular package, imported only from _test.go files.
package storagetest

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
	"math/rand/v2"
	"slices"
	"sync"
	"testing"

	"github.com/guiferpa/hound/internal/storage"
)

// Opener returns a new, empty engine for one test. The suite closes it.
type Opener func(t *testing.T) storage.Engine

// Run runs every contract test against engines made by open, each test on a
// fresh engine as its own subtest.
func Run(t *testing.T, open Opener) {
	tests := []struct {
		name string
		fn   func(*testing.T, storage.Engine)
	}{
		{"PutGet", testPutGet},
		{"LastWriteWins", testLastWriteWins},
		{"Delete", testDelete},
		{"DeleteMissingKeySucceeds", testDeleteMissingKey},
		{"EmptyValueIsAValue", testEmptyValue},
		{"BinaryKeysAndValues", testBinaryKeysAndValues},
		{"EmptyKeyIsRejected", testEmptyKey},
		{"CallerMayReuseBuffers", testReuseBuffers},
		{"ScanRanges", testScanRanges},
		{"ScanSeesOnlyLiveValues", testScanLiveValues},
		{"IteratorAfterCloseIsExhausted", testIteratorAfterClose},
		{"UseAfterClose", testUseAfterClose},
		{"ConcurrentUse", testConcurrentUse},
		{"MatchesModel", testMatchesModel},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			e := open(t)
			t.Cleanup(func() { _ = e.Close() }) // ErrClosed if the test closed it
			tc.fn(t, e)
		})
	}
}

func mustPut(t *testing.T, e storage.Engine, key, value string) {
	t.Helper()
	if err := e.Put([]byte(key), []byte(value)); err != nil {
		t.Fatalf("Put(%q): %v", key, err)
	}
}

func mustDelete(t *testing.T, e storage.Engine, key string) {
	t.Helper()
	if err := e.Delete([]byte(key)); err != nil {
		t.Fatalf("Delete(%q): %v", key, err)
	}
}

func assertGet(t *testing.T, e storage.Engine, key, want string) {
	t.Helper()
	got, err := e.Get([]byte(key))
	if err != nil {
		t.Fatalf("Get(%q): %v", key, err)
	}
	if string(got) != want {
		t.Fatalf("Get(%q) = %q, want %q", key, got, want)
	}
}

func assertNotFound(t *testing.T, e storage.Engine, key string) {
	t.Helper()
	if _, err := e.Get([]byte(key)); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("Get(%q) error = %v, want ErrNotFound", key, err)
	}
}

// collect drains a Scan into "key=value" strings, copying as it goes because
// Key and Value are only valid until the next call to Next.
func collect(t *testing.T, e storage.Engine, start, end []byte) []string {
	t.Helper()
	it, err := e.Scan(start, end)
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	defer func() { _ = it.Close() }()
	var got []string
	for it.Next() {
		got = append(got, string(it.Key())+"="+string(it.Value()))
	}
	if err := it.Err(); err != nil {
		t.Fatalf("iterate: %v", err)
	}
	return got
}

func testPutGet(t *testing.T, e storage.Engine) {
	mustPut(t, e, "a", "1")
	mustPut(t, e, "b", "2")
	assertGet(t, e, "a", "1")
	assertGet(t, e, "b", "2")
	assertNotFound(t, e, "c")
}

func testLastWriteWins(t *testing.T, e storage.Engine) {
	mustPut(t, e, "k", "old")
	mustPut(t, e, "k", "new")
	assertGet(t, e, "k", "new")
}

func testDelete(t *testing.T, e storage.Engine) {
	mustPut(t, e, "k", "v")
	mustDelete(t, e, "k")
	assertNotFound(t, e, "k")

	// Written again after the delete: the key is back.
	mustPut(t, e, "k", "back")
	assertGet(t, e, "k", "back")
}

// Delete is idempotent, so a caller can retry it after a timeout.
func testDeleteMissingKey(t *testing.T, e storage.Engine) {
	mustDelete(t, e, "ghost")
	mustDelete(t, e, "ghost")
}

func testEmptyValue(t *testing.T, e storage.Engine) {
	mustPut(t, e, "k", "")
	assertGet(t, e, "k", "")
}

func testBinaryKeysAndValues(t *testing.T, e storage.Engine) {
	key := []byte{0x00, '\n', ' ', 0xff}
	value := []byte("line1\nline2\x00")
	if err := e.Put(key, value); err != nil {
		t.Fatal(err)
	}
	got, err := e.Get(key)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, value) {
		t.Fatalf("Get = %q, want %q", got, value)
	}
}

func testEmptyKey(t *testing.T, e storage.Engine) {
	if err := e.Put(nil, []byte("v")); !errors.Is(err, storage.ErrEmptyKey) {
		t.Errorf("Put: %v, want ErrEmptyKey", err)
	}
	if err := e.Delete([]byte{}); !errors.Is(err, storage.ErrEmptyKey) {
		t.Errorf("Delete: %v, want ErrEmptyKey", err)
	}
	if _, err := e.Get(nil); !errors.Is(err, storage.ErrEmptyKey) {
		t.Errorf("Get: %v, want ErrEmptyKey", err)
	}
}

// Slices cross the port by copy in both directions.
func testReuseBuffers(t *testing.T, e storage.Engine) {
	key, value := []byte("k"), []byte("v")
	if err := e.Put(key, value); err != nil {
		t.Fatal(err)
	}
	key[0], value[0] = 'x', 'x'
	assertGet(t, e, "k", "v")

	got, err := e.Get([]byte("k"))
	if err != nil {
		t.Fatal(err)
	}
	got[0] = 'z'
	assertGet(t, e, "k", "v")
}

func testScanRanges(t *testing.T, e storage.Engine) {
	// Written out of order: Scan returns key order, whatever the write order.
	for _, k := range []string{"d", "b", "e", "a", "c"} {
		mustPut(t, e, k, k+k)
	}

	tests := []struct {
		name       string
		start, end []byte
		want       []string
	}{
		{"unbounded", nil, nil, []string{"a=aa", "b=bb", "c=cc", "d=dd", "e=ee"}},
		{"half-open", []byte("b"), []byte("d"), []string{"b=bb", "c=cc"}},
		{"from start", nil, []byte("c"), []string{"a=aa", "b=bb"}},
		{"to end", []byte("d"), nil, []string{"d=dd", "e=ee"}},
		{"bounds between keys", []byte("bb"), []byte("dd"), []string{"c=cc", "d=dd"}},
		{"single key", []byte("c"), []byte("c\x00"), []string{"c=cc"}},
		{"empty range", []byte("c"), []byte("c"), nil},
		{"inverted range", []byte("d"), []byte("b"), nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := collect(t, e, tt.start, tt.end); !slices.Equal(got, tt.want) {
				t.Fatalf("Scan = %v, want %v", got, tt.want)
			}
		})
	}
}

func testScanLiveValues(t *testing.T, e storage.Engine) {
	mustPut(t, e, "a", "old")
	mustPut(t, e, "b", "gone")
	mustPut(t, e, "a", "new")
	mustDelete(t, e, "b")
	mustPut(t, e, "c", "kept")

	want := []string{"a=new", "c=kept"}
	if got := collect(t, e, nil, nil); !slices.Equal(got, want) {
		t.Fatalf("Scan = %v, want %v", got, want)
	}
}

func testIteratorAfterClose(t *testing.T, e storage.Engine) {
	mustPut(t, e, "a", "1")
	it, err := e.Scan(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := it.Close(); err != nil {
		t.Fatal(err)
	}
	if it.Next() {
		t.Fatal("Next after Close = true, want false")
	}
}

func testUseAfterClose(t *testing.T, e storage.Engine) {
	if err := e.Close(); err != nil {
		t.Fatal(err)
	}
	if err := e.Put([]byte("k"), []byte("v")); !errors.Is(err, storage.ErrClosed) {
		t.Errorf("Put: %v, want ErrClosed", err)
	}
	if err := e.Delete([]byte("k")); !errors.Is(err, storage.ErrClosed) {
		t.Errorf("Delete: %v, want ErrClosed", err)
	}
	if _, err := e.Get([]byte("k")); !errors.Is(err, storage.ErrClosed) {
		t.Errorf("Get: %v, want ErrClosed", err)
	}
	if _, err := e.Scan(nil, nil); !errors.Is(err, storage.ErrClosed) {
		t.Errorf("Scan: %v, want ErrClosed", err)
	}
	if err := e.Close(); !errors.Is(err, storage.ErrClosed) {
		t.Errorf("second Close: %v, want ErrClosed", err)
	}
}

// Engines are safe for concurrent use by goroutines. Run with -race, which
// make test does, this also catches unsynchronized access.
func testConcurrentUse(t *testing.T, e storage.Engine) {
	const writers, perWriter = 8, 50

	var wg sync.WaitGroup
	for w := range writers {
		wg.Go(func() {
			for i := range perWriter {
				key := fmt.Appendf(nil, "w%d-k%03d", w, i)
				if err := e.Put(key, key); err != nil {
					t.Error(err)
					return
				}
				if _, err := e.Get(key); err != nil {
					t.Error(err)
					return
				}
			}
		})
	}
	wg.Go(func() { // a reader scanning while the writers write
		for range perWriter {
			it, err := e.Scan(nil, nil)
			if err != nil {
				t.Error(err)
				return
			}
			for it.Next() {
			}
			if err := it.Close(); err != nil {
				t.Error(err)
				return
			}
		}
	})
	wg.Wait()

	if got := len(collect(t, e, nil, nil)); got != writers*perWriter {
		t.Fatalf("Scan found %d keys, want %d", got, writers*perWriter)
	}
}

// testMatchesModel is a model-based test: it applies a long random sequence
// of operations to the engine and to a plain Go map, the model, and checks
// after every step that both agree. The map is obviously correct, so any
// disagreement is an engine bug. A small key alphabet forces overwrites and
// deletes of keys that exist. The seed is fixed, so a failure replays
// identically.
//
// The model sorts with slices.Sort: as test code it may use the standard
// library as an oracle for the ordering our engines build by hand.
func testMatchesModel(t *testing.T, e storage.Engine) {
	rng := rand.New(rand.NewPCG(7, 11))
	model := map[string]string{}
	randKey := func() string { return string(rune('a'+rng.IntN(6))) + string(rune('a'+rng.IntN(3))) }

	for step := range 400 {
		switch op := rng.IntN(10); {
		case op < 4: // Put
			k, v := randKey(), fmt.Sprint(step)
			mustPut(t, e, k, v)
			model[k] = v
		case op < 6: // Delete
			k := randKey()
			mustDelete(t, e, k)
			delete(model, k)
		case op < 8: // Get
			k := randKey()
			want, ok := model[k]
			got, err := e.Get([]byte(k))
			switch {
			case !ok && !errors.Is(err, storage.ErrNotFound):
				t.Fatalf("step %d: Get(%q) = %q, %v; model: absent", step, k, got, err)
			case ok && (err != nil || string(got) != want):
				t.Fatalf("step %d: Get(%q) = %q, %v; model: %q", step, k, got, err, want)
			}
		default: // Scan over a random range
			lo, hi := randKey(), randKey()
			var want []string
			for _, k := range slices.Sorted(maps.Keys(model)) {
				if lo <= k && k < hi {
					want = append(want, k+"="+model[k])
				}
			}
			if got := collect(t, e, []byte(lo), []byte(hi)); !slices.Equal(got, want) {
				t.Fatalf("step %d: Scan(%q, %q) = %v; model: %v", step, lo, hi, got, want)
			}
		}
	}
}
