// Package storage defines the driven port between Hound's relational core and
// the engines that keep bytes durable and ordered.
//
// The port is an ordered key-value store: keys and values are opaque byte
// strings, and keys are ordered by bytes.Compare. The relational layer encodes
// tables, rows and indexes into keys on top of it, so any engine that honours
// this contract (an append-only file, a skip list, a B+Tree, an LSM-Tree) can
// back the whole database.
package storage

import "errors"

// Errors shared by every Engine implementation. Callers compare with
// errors.Is, so adapters may wrap them with more context.
var (
	// ErrNotFound reports that a key has no live value.
	ErrNotFound = errors.New("storage: key not found")

	// ErrEmptyKey reports an empty key. Keys are non-empty so that a nil
	// bound in Scan can mean "unbounded" without ambiguity.
	ErrEmptyKey = errors.New("storage: empty key")

	// ErrClosed reports use of an Engine or Iterator after Close.
	ErrClosed = errors.New("storage: closed")
)

// Engine is an ordered key-value store.
//
// Implementations are safe for concurrent use by multiple goroutines. Slices
// passed in may be reused by the caller after the call returns, and slices
// returned by Get belong to the caller, so implementations copy across the
// boundary in both directions.
type Engine interface {
	// Get returns the live value stored under key, or ErrNotFound.
	Get(key []byte) ([]byte, error)

	// Put stores value under key, replacing any previous value.
	Put(key, value []byte) error

	// Delete removes key. Deleting a missing key is not an error.
	Delete(key []byte) error

	// Scan returns an iterator over the live keys k with start <= k < end,
	// in ascending order. A nil start means the first key; a nil end means
	// past the last key.
	Scan(start, end []byte) (Iterator, error)

	// Close releases the engine's resources. Every later call returns
	// ErrClosed.
	Close() error
}

// Iterator walks a range of key-value pairs in ascending key order.
//
// Typical use:
//
//	it, err := engine.Scan(start, end)
//	if err != nil { ... }
//	defer it.Close()
//	for it.Next() {
//		use(it.Key(), it.Value())
//	}
//	if err := it.Err(); err != nil { ... }
type Iterator interface {
	// Next advances to the next pair and reports whether one exists. It
	// must be called before the first Key or Value.
	Next() bool

	// Key returns the current key. The slice is valid until the next call
	// to Next; copy it to keep it longer.
	Key() []byte

	// Value returns the current value, with the same lifetime as Key.
	Value() []byte

	// Err returns the first error met while iterating, if any.
	Err() error

	// Close releases the iterator's resources. After Close, Next returns
	// false.
	Close() error
}
