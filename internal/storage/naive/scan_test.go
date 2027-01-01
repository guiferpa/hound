package naive

import (
	"bytes"
	"errors"
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/guiferpa/hound/internal/storage"
)

// collect drains a Scan into "key=value" strings.
func collect(t *testing.T, s *Store, start, end []byte) []string {
	t.Helper()
	it, err := s.Scan(start, end)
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

func TestScanRanges(t *testing.T) {
	s, _ := openTemp(t)
	// Written out of order: the log keeps arrival order, Scan must sort.
	for _, k := range []string{"d", "b", "e", "a", "c"} {
		mustPut(t, s, k, k+k)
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
		{"empty range", []byte("c"), []byte("c"), nil},
		{"inverted range", []byte("d"), []byte("b"), nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := collect(t, s, tt.start, tt.end); !slices.Equal(got, tt.want) {
				t.Fatalf("Scan = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestScanSeesOnlyLiveValues(t *testing.T) {
	s, _ := openTemp(t)
	mustPut(t, s, "a", "old")
	mustPut(t, s, "b", "gone")
	mustPut(t, s, "a", "new")
	if err := s.Delete([]byte("b")); err != nil {
		t.Fatal(err)
	}
	mustPut(t, s, "c", "kept")

	want := []string{"a=new", "c=kept"}
	if got := collect(t, s, nil, nil); !slices.Equal(got, want) {
		t.Fatalf("Scan = %v, want %v", got, want)
	}
}

func TestScanIsASnapshot(t *testing.T) {
	s, _ := openTemp(t)
	mustPut(t, s, "a", "1")
	it, err := s.Scan(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = it.Close() }()
	mustPut(t, s, "b", "2")

	var n int
	for it.Next() {
		n++
	}
	if n != 1 {
		t.Fatalf("iterator saw %d pairs, want 1 (the snapshot)", n)
	}
}

func TestIteratorAfterCloseIsExhausted(t *testing.T) {
	s, _ := openTemp(t)
	mustPut(t, s, "a", "1")
	it, err := s.Scan(nil, nil)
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

func TestScanAfterClose(t *testing.T) {
	s, _ := openTemp(t)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Scan(nil, nil); !errors.Is(err, storage.ErrClosed) {
		t.Fatalf("Scan: %v, want ErrClosed", err)
	}
}

// The stdlib sort is the oracle for our hand-rolled one.
func TestInsertionSortMatchesOracle(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	for range 200 {
		n := rng.IntN(40)
		pairs := make([]pair, n)
		for i := range pairs {
			key := make([]byte, 1+rng.IntN(3))
			for j := range key {
				key[j] = byte('a' + rng.IntN(4)) // small alphabet: many ties
			}
			pairs[i] = pair{key: key, value: []byte{byte(i)}}
		}
		want := slices.Clone(pairs)
		slices.SortStableFunc(want, func(a, b pair) int { return bytes.Compare(a.key, b.key) })

		insertionSort(pairs)
		for i := range pairs {
			// Comparing values too checks stability: equal keys keep input order.
			if !bytes.Equal(pairs[i].key, want[i].key) || !bytes.Equal(pairs[i].value, want[i].value) {
				t.Fatalf("insertionSort differs from oracle at %d: got %q, want %q", i, pairs[i].key, want[i].key)
			}
		}
	}
}
