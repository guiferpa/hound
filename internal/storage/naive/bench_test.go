package naive

import (
	"fmt"
	"path/filepath"
	"testing"
)

// logSizes are the numbers of lines in the log for each benchmark. Each size
// is 10x the last, so the ratio between results reads off the complexity:
// ~10x slower per step means O(n), flat means O(1).
var logSizes = []int{1_000, 10_000, 100_000}

func benchStore(b *testing.B, lines int) *Store {
	b.Helper()
	s, err := Open(filepath.Join(b.TempDir(), "naive.log"))
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = s.Close() })
	for i := range lines {
		key := fmt.Appendf(nil, "key-%08d", i)
		if err := s.Put(key, []byte("value")); err != nil {
			b.Fatal(err)
		}
	}
	return s
}

// BenchmarkGet reads one key from logs of growing size. Get replays every
// line, so its time grows linearly with the log: the cost an index removes.
func BenchmarkGet(b *testing.B) {
	for _, n := range logSizes {
		b.Run(fmt.Sprintf("lines=%d", n), func(b *testing.B) {
			s := benchStore(b, n)
			key := fmt.Appendf(nil, "key-%08d", n/2)
			for b.Loop() {
				if _, err := s.Get(key); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// BenchmarkPut appends to logs of growing size. Put never reads the log, so
// its time stays flat: the one thing the naive store does well.
func BenchmarkPut(b *testing.B) {
	for _, n := range logSizes {
		b.Run(fmt.Sprintf("lines=%d", n), func(b *testing.B) {
			s := benchStore(b, n)
			key := []byte("key-new")
			for b.Loop() {
				if err := s.Put(key, []byte("value")); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
