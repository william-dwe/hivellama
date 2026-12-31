package repository

import (
	"path/filepath"
	"testing"
)

func TestFreeDiskIsMeasuredWhereTheModelsAre(t *testing.T) {
	// The folder does not exist before the first download: its parent answers.
	if n, known := NewHostRepository(filepath.Join(t.TempDir(), "not", "yet")).FreeDiskBytes(); !known || n == 0 {
		t.Errorf("got %d, %v", n, known)
	}
}
