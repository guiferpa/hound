package naive

import (
	"bytes"

	"github.com/guiferpa/hound/internal/storage"
)

// The naive store satisfies the storage port.
var _ storage.Engine = (*Store)(nil)

// Scan replays the whole log into a map of live keys, keeps those in
// [start, end), and sorts them with insertion sort. The log has no order, so
// every scan pays O(n) to read plus O(k²) worst case to sort k matches.
//
// The iterator walks a snapshot taken at the call: writes made while
// iterating are not seen.
func (s *Store) Scan(start, end []byte) (storage.Iterator, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, storage.ErrClosed
	}

	live := map[string][]byte{}
	err := s.replay(func(r record) {
		if r.op == opDel {
			delete(live, string(r.key))
			return
		}
		live[string(r.key)] = r.value
	})
	if err != nil {
		return nil, err
	}

	pairs := make([]pair, 0, len(live))
	for k, v := range live {
		key := []byte(k)
		if inRange(key, start, end) {
			pairs = append(pairs, pair{key: key, value: v})
		}
	}
	insertionSort(pairs)
	return &iterator{pairs: pairs, pos: -1}, nil
}

// inRange reports whether start <= key < end, where a nil bound is open.
func inRange(key, start, end []byte) bool {
	if start != nil && bytes.Compare(key, start) < 0 {
		return false
	}
	if end != nil && bytes.Compare(key, end) >= 0 {
		return false
	}
	return true
}

type pair struct {
	key, value []byte
}

// insertionSort orders pairs by key, ascending. It grows a sorted prefix one
// element at a time, shifting larger keys right to open a slot:
//
//	[3 5 8 | 4 1]  take 4, shift 8 and 5 right  ->  [3 4 5 8 | 1]
//
// O(n²) comparisons in the worst case (reverse order), O(n) when the input is
// already sorted, O(1) extra space, and stable. Fine for a handful of keys,
// and a deliberate weak spot here: a real engine keeps keys sorted on disk so
// it never has to sort at read time.
func insertionSort(pairs []pair) {
	for i := 1; i < len(pairs); i++ {
		cur := pairs[i]
		j := i - 1
		for j >= 0 && bytes.Compare(pairs[j].key, cur.key) > 0 {
			pairs[j+1] = pairs[j]
			j--
		}
		pairs[j+1] = cur
	}
}

// iterator walks a sorted snapshot of pairs.
type iterator struct {
	pairs  []pair
	pos    int
	closed bool
}

func (it *iterator) Next() bool {
	if it.closed || it.pos+1 >= len(it.pairs) {
		it.pos = len(it.pairs)
		return false
	}
	it.pos++
	return true
}

func (it *iterator) Key() []byte   { return it.pairs[it.pos].key }
func (it *iterator) Value() []byte { return it.pairs[it.pos].value }
func (it *iterator) Err() error    { return nil }

func (it *iterator) Close() error {
	it.closed = true
	it.pairs = nil
	return nil
}
