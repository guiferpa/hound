// Package naive is the simplest storage engine that could work: an
// append-only text file that every read scans from the start.
//
// The name follows the computer science sense of "naive": the most direct
// solution, written with none of the field's techniques, like naive string
// search or naive recursive Fibonacci. It is naive because it assumes
// nothing goes wrong: the data stays small, the process never crashes
// mid-write, there is a single writer, disk space is endless, and related
// writes never get split apart.
//
// It exists to fail, and to be measured against. Writes are cheap appends,
// but every Get reads the whole file, the file grows with every overwrite
// and delete, a crash mid-write leaves a torn line, and nothing makes two
// writes atomic together. Each later engine in Hound answers one of these
// failures, and benchmarks compare it against this baseline.
package naive

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"sync"

	"github.com/guiferpa/hound/internal/storage"
)

// Store is an append-only log file. Its zero value is not usable; call Open.
type Store struct {
	mu     sync.Mutex
	f      *os.File
	closed bool
}

// Open opens the log at path, creating it if needed.
func Open(path string) (*Store, error) {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_APPEND, 0o644)
	if err != nil {
		return nil, fmt.Errorf("naive: open %s: %w", path, err)
	}
	return &Store{f: f}, nil
}

// Put appends a PUT line. O(1): it never reads the log. There is no fsync, so
// a crash can lose the write or leave half of it on disk.
func (s *Store) Put(key, value []byte) error {
	if len(key) == 0 {
		return storage.ErrEmptyKey
	}
	return s.append(record{op: opPut, key: key, value: value})
}

// Delete appends a DEL line, a tombstone. O(1), and the log never shrinks.
func (s *Store) Delete(key []byte) error {
	if len(key) == 0 {
		return storage.ErrEmptyKey
	}
	return s.append(record{op: opDel, key: key})
}

// Get replays the whole log and returns the last value written for key.
// O(n) in the number of lines ever written, live or not.
func (s *Store) Get(key []byte) ([]byte, error) {
	if len(key) == 0 {
		return nil, storage.ErrEmptyKey
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, storage.ErrClosed
	}

	var value []byte
	err := s.replay(func(r record) {
		if string(r.key) != string(key) {
			return
		}
		// Last write wins: a later PUT replaces, a later DEL erases.
		value = r.value
	})
	if err != nil {
		return nil, err
	}
	if value == nil {
		return nil, storage.ErrNotFound
	}
	return value, nil
}

// Close closes the log file.
func (s *Store) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return storage.ErrClosed
	}
	s.closed = true
	if err := s.f.Close(); err != nil {
		return fmt.Errorf("naive: close: %w", err)
	}
	return nil
}

func (s *Store) append(r record) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return storage.ErrClosed
	}
	if _, err := s.f.Write(r.encode()); err != nil {
		return fmt.Errorf("naive: append: %w", err)
	}
	return nil
}

// replay calls fn for every record in the log, oldest first. The caller
// holds s.mu. It stops at the first line that does not decode.
func (s *Store) replay(fn func(record)) error {
	// A section reader reads from offset 0 independently of the append
	// offset, so replaying never disturbs writes.
	rd := bufio.NewReader(io.NewSectionReader(s.f, 0, 1<<63-1))
	for offset := int64(0); ; {
		line, err := rd.ReadBytes('\n')
		if errors.Is(err, io.EOF) && len(line) == 0 {
			return nil
		}
		if err != nil && !errors.Is(err, io.EOF) {
			return fmt.Errorf("naive: read: %w", err)
		}
		r, decErr := decodeRecord(line)
		if decErr != nil {
			return fmt.Errorf("%w at offset %d", decErr, offset)
		}
		fn(r)
		offset += int64(len(line))
	}
}
