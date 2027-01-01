package naive

import (
	"bytes"
	"math/rand/v2"
	"slices"
	"testing"
)

// Snapshot iterators are a naive-specific choice: the port does not promise
// them, so this test is not in the contract suite.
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
