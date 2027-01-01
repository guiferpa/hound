package naive

import (
	"path/filepath"
	"testing"

	"github.com/guiferpa/hound/internal/storage"
	"github.com/guiferpa/hound/internal/storage/storagetest"
)

// TestContract runs the storage port's contract suite against the naive
// store. The tests in this package cover only what is naive-specific: the
// log format, reopening, snapshot iterators, the sort, and the failures.
func TestContract(t *testing.T) {
	storagetest.Run(t, func(t *testing.T) storage.Engine {
		s, err := Open(filepath.Join(t.TempDir(), "naive.log"))
		if err != nil {
			t.Fatal(err)
		}
		return s
	})
}
