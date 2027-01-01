package naive

import (
	"bytes"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"testing"

	"github.com/guiferpa/hound/internal/storage"
)

func openTemp(t *testing.T) (*Store, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "naive.log")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s, path
}

func mustPut(t *testing.T, s *Store, key, value string) {
	t.Helper()
	if err := s.Put([]byte(key), []byte(value)); err != nil {
		t.Fatalf("Put(%q): %v", key, err)
	}
}

func assertGet(t *testing.T, s *Store, key, want string) {
	t.Helper()
	got, err := s.Get([]byte(key))
	if err != nil {
		t.Fatalf("Get(%q): %v", key, err)
	}
	if string(got) != want {
		t.Fatalf("Get(%q) = %q, want %q", key, got, want)
	}
}

func assertNotFound(t *testing.T, s *Store, key string) {
	t.Helper()
	if _, err := s.Get([]byte(key)); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("Get(%q) error = %v, want ErrNotFound", key, err)
	}
}

func TestPutGet(t *testing.T) {
	s, _ := openTemp(t)
	mustPut(t, s, "a", "1")
	mustPut(t, s, "b", "2")
	assertGet(t, s, "a", "1")
	assertGet(t, s, "b", "2")
	assertNotFound(t, s, "c")
}

func TestLastWriteWins(t *testing.T) {
	s, _ := openTemp(t)
	mustPut(t, s, "k", "old")
	mustPut(t, s, "k", "new")
	assertGet(t, s, "k", "new")
}

func TestDelete(t *testing.T) {
	s, _ := openTemp(t)
	mustPut(t, s, "k", "v")
	if err := s.Delete([]byte("k")); err != nil {
		t.Fatal(err)
	}
	assertNotFound(t, s, "k")

	// Written again after the tombstone: the later PUT wins.
	mustPut(t, s, "k", "back")
	assertGet(t, s, "k", "back")
}

func TestDeleteMissingKeySucceeds(t *testing.T) {
	s, _ := openTemp(t)
	if err := s.Delete([]byte("ghost")); err != nil {
		t.Fatalf("Delete missing key: %v", err)
	}
}

func TestEmptyValueIsAValue(t *testing.T) {
	s, _ := openTemp(t)
	mustPut(t, s, "k", "")
	assertGet(t, s, "k", "")
}

func TestBinaryKeysAndValues(t *testing.T) {
	s, _ := openTemp(t)
	key := []byte{0x00, '\n', ' ', 0xff}
	value := []byte("line1\nline2")
	if err := s.Put(key, value); err != nil {
		t.Fatal(err)
	}
	got, err := s.Get(key)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, value) {
		t.Fatalf("Get = %q, want %q", got, value)
	}
}

func TestEmptyKeyIsRejected(t *testing.T) {
	s, _ := openTemp(t)
	if err := s.Put(nil, []byte("v")); !errors.Is(err, storage.ErrEmptyKey) {
		t.Errorf("Put: %v, want ErrEmptyKey", err)
	}
	if err := s.Delete([]byte{}); !errors.Is(err, storage.ErrEmptyKey) {
		t.Errorf("Delete: %v, want ErrEmptyKey", err)
	}
	if _, err := s.Get(nil); !errors.Is(err, storage.ErrEmptyKey) {
		t.Errorf("Get: %v, want ErrEmptyKey", err)
	}
}

func TestDataSurvivesReopen(t *testing.T) {
	s, path := openTemp(t)
	mustPut(t, s, "a", "1")
	mustPut(t, s, "b", "2")
	if err := s.Delete([]byte("b")); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	reopened, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reopened.Close() }()
	assertGet(t, reopened, "a", "1")
	assertNotFound(t, reopened, "b")
}

func TestCallerMayReuseBuffers(t *testing.T) {
	s, _ := openTemp(t)
	key, value := []byte("k"), []byte("v")
	if err := s.Put(key, value); err != nil {
		t.Fatal(err)
	}
	key[0], value[0] = 'x', 'x'
	assertGet(t, s, "k", "v")

	got, _ := s.Get([]byte("k"))
	got[0] = 'z'
	assertGet(t, s, "k", "v")
}

func TestUseAfterClose(t *testing.T) {
	s, _ := openTemp(t)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if err := s.Put([]byte("k"), []byte("v")); !errors.Is(err, storage.ErrClosed) {
		t.Errorf("Put: %v, want ErrClosed", err)
	}
	if err := s.Delete([]byte("k")); !errors.Is(err, storage.ErrClosed) {
		t.Errorf("Delete: %v, want ErrClosed", err)
	}
	if _, err := s.Get([]byte("k")); !errors.Is(err, storage.ErrClosed) {
		t.Errorf("Get: %v, want ErrClosed", err)
	}
	if err := s.Close(); !errors.Is(err, storage.ErrClosed) {
		t.Errorf("second Close: %v, want ErrClosed", err)
	}
}

// Within one process, the mutex makes the store safe for concurrent use. Phase
// 00.3 shows what happens across processes, where no mutex is shared.
func TestConcurrentUseWithinOneProcess(t *testing.T) {
	s, _ := openTemp(t)
	const writers, perWriter = 8, 50

	var wg sync.WaitGroup
	for w := range writers {
		wg.Go(func() {
			for i := range perWriter {
				key := fmt.Sprintf("w%d-k%d", w, i)
				if err := s.Put([]byte(key), []byte(key)); err != nil {
					t.Error(err)
					return
				}
				if _, err := s.Get([]byte(key)); err != nil {
					t.Error(err)
					return
				}
			}
		})
	}
	wg.Wait()

	for w := range writers {
		for i := range perWriter {
			key := fmt.Sprintf("w%d-k%d", w, i)
			assertGet(t, s, key, key)
		}
	}
}
