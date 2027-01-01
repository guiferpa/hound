package storage_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/guiferpa/hound/internal/storage"
	"github.com/guiferpa/hound/internal/storage/naive"
)

// openEngine opens a throwaway naive store. Any adapter would do: these
// examples exercise the port, not the engine behind it.
func openEngine() (storage.Engine, func()) {
	dir, err := os.MkdirTemp("", "hound-example-")
	if err != nil {
		panic(err)
	}
	engine, err := naive.Open(filepath.Join(dir, "example.log"))
	if err != nil {
		panic(err)
	}
	return engine, func() {
		_ = engine.Close()
		_ = os.RemoveAll(dir)
	}
}

// Get is a point lookup: one exact key in, its live value or ErrNotFound out.
func ExampleEngine_Get() {
	engine, done := openEngine()
	defer done()

	_ = engine.Put([]byte("users/1"), []byte("ana"))
	_ = engine.Put([]byte("users/1"), []byte("ana v2")) // replaces

	value, err := engine.Get([]byte("users/1"))
	fmt.Printf("%s %v\n", value, err)

	_, err = engine.Get([]byte("users/9"))
	fmt.Println(errors.Is(err, storage.ErrNotFound))
	// Output:
	// ana v2 <nil>
	// true
}

// Delete removes a key; deleting a key that is not there is not an error.
func ExampleEngine_Delete() {
	engine, done := openEngine()
	defer done()

	_ = engine.Put([]byte("k"), []byte("v"))
	fmt.Println(engine.Delete([]byte("k")))
	fmt.Println(engine.Delete([]byte("k"))) // already gone: still nil

	_, err := engine.Get([]byte("k"))
	fmt.Println(errors.Is(err, storage.ErrNotFound))
	// Output:
	// <nil>
	// <nil>
	// true
}

// Scan walks a half-open key range [start, end) in ascending key order, no
// matter the order the keys were written in.
func ExampleEngine_Scan() {
	engine, done := openEngine()
	defer done()

	for _, k := range []string{"d", "b", "e", "a", "c"} {
		_ = engine.Put([]byte(k), []byte("value of "+k))
	}

	it, err := engine.Scan([]byte("b"), []byte("d")) // b <= key < d
	if err != nil {
		panic(err)
	}
	defer func() { _ = it.Close() }()
	for it.Next() {
		fmt.Printf("%s = %s\n", it.Key(), it.Value())
	}
	if err := it.Err(); err != nil {
		panic(err)
	}
	// Output:
	// b = value of b
	// c = value of c
}

// A prefix scan reads every key that starts with a prefix p by scanning
// [p, p with its last byte incremented). This is how the relational layer
// reads a whole table: every row key starts with the table's id.
func ExampleEngine_Scan_prefix() {
	engine, done := openEngine()
	defer done()

	_ = engine.Put([]byte{0x07, 0x01}, []byte("users row 1"))
	_ = engine.Put([]byte{0x07, 0x02}, []byte("users row 2"))
	_ = engine.Put([]byte{0x09, 0x01}, []byte("orders row 1"))

	it, err := engine.Scan([]byte{0x07}, []byte{0x08}) // every key starting with 07
	if err != nil {
		panic(err)
	}
	defer func() { _ = it.Close() }()
	for it.Next() {
		fmt.Printf("% x = %s\n", it.Key(), it.Value())
	}
	// Output:
	// 07 01 = users row 1
	// 07 02 = users row 2
}

// A nil bound leaves that side of the range open: Scan(nil, nil) reads
// everything, and the caller may stop early without reading the rest.
func ExampleEngine_Scan_unbounded() {
	engine, done := openEngine()
	defer done()

	for _, k := range []string{"c", "a", "b"} {
		_ = engine.Put([]byte(k), nil)
	}

	it, err := engine.Scan(nil, nil)
	if err != nil {
		panic(err)
	}
	defer func() { _ = it.Close() }()
	for n := 0; n < 2 && it.Next(); n++ { // like LIMIT 2
		fmt.Printf("%s\n", it.Key())
	}
	// Output:
	// a
	// b
}
