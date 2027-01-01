package repository

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFreeDiskIsMeasuredWhereTheModelsAre(t *testing.T) {
	// The folder does not exist before the first download: its parent answers.
	if n, known := NewHostRepository(filepath.Join(t.TempDir(), "not", "yet")).FreeDiskBytes(); !known || n == 0 {
		t.Errorf("got %d, %v", n, known)
	}
}

func TestModelsFolderIsGuessedUntilOllamaShowsIt(t *testing.T) {
	home, big := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("OLLAMA_MODELS", "")
	blobs := filepath.Join(big, "blobs")
	file := filepath.Join(blobs, "sha256-"+strings.Repeat("ab", 32))
	if err := errors.Join(os.Mkdir(blobs, 0o700), os.WriteFile(file, nil, 0o600), os.Mkdir(filepath.Join(home, ".ollama"), 0o700),
		os.Symlink(big, filepath.Join(home, ".ollama", "models"))); err != nil {
		t.Fatal(err)
	}
	h := NewHostRepository("")
	// The models folder itself, which may be a link to another disk.
	if dir, _ := h.blobs(); dir != filepath.Join(home, ".ollama", "models", "blobs") || !h.GuessesDisk() {
		t.Errorf("starts with %s, guess %v", dir, h.GuessesDisk())
	}
	for _, bad := range []string{"", "qwen", "/etc/hostname", file + "0"} {
		if h.LocateModels(bad) || !h.GuessesDisk() {
			t.Errorf("believed %q", bad)
		}
	}
	if !h.LocateModels(file) || h.GuessesDisk() {
		t.Error("still guessing")
	}
	if dir, _ := h.blobs(); dir != blobs {
		t.Errorf("reads %s", dir)
	}
	if NewHostRepository(big).GuessesDisk() {
		t.Error("guesses its own folder")
	}
	t.Setenv("OLLAMA_MODELS", big)
	if NewHostRepository("").GuessesDisk() {
		t.Error("guesses a folder it was told")
	}
}

func TestPartialFileCountsWhatItReallyTakes(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("OLLAMA_MODELS", "")
	blobs := filepath.Join(home, ".ollama", "models", "blobs")
	if err := os.MkdirAll(blobs, 0o700); err != nil {
		t.Fatal(err)
	}
	digest := strings.Repeat("ab", 32)
	for _, name := range []string{"sha256-" + digest + "-partial", "sha256-" + strings.Repeat("cd", 32) + ".tmp"} {
		f, err := os.Create(filepath.Join(blobs, name))
		if err != nil {
			t.Fatal(err)
		}
		_, werr := f.Write(make([]byte, 1<<20))
		if err := errors.Join(werr, f.Truncate(50<<20), f.Sync(), f.Close()); err != nil {
			t.Fatal(err)
		}
	}
	h := NewHostRepository("")
	if n := h.PartialBytes("model"); n < 1<<20 || n > 2<<20 || !h.GuessesDisk() {
		t.Errorf("many files: %d", n)
	}
	for _, part := range []string{"manifest", "*", "ffffffffffff"} {
		if n := h.PartialBytes(part); n != 0 || !h.GuessesDisk() {
			t.Errorf("%s: %d", part, n)
		}
	}
	if n := h.PartialBytes(digest[:12]); n < 1<<20 || n > 2<<20 {
		t.Errorf("one file: %d", n)
	}
	if h.GuessesDisk() {
		t.Error("the download was seen, so the folder is known")
	}
}

// What vm_stat prints on a Mac with 16 KB pages. Only labels and numbers matter.
const vmStat = `Mach Virtual Memory Statistics: (page size of 16384 bytes)
Pages free:                               10000.
Pages active:                            200000.
Pages inactive:                          190000.
Pages speculative:                         5000.
Pages throttled:                              0.
Pages wired down:                        100000.
Pages purgeable:                           4000.
"Translation faults":                 123456789.
Pages copy-on-write:                    1234567.
File-backed pages:                       150000.
Anonymous pages:                         240000.
Pages stored in compressor:              300000.
Pages occupied by compressor:             50000.
Swapouts:                                     0.
`

func TestMacMemoryUseLeavesOutFileCache(t *testing.T) {
	// 240000 anonymous - 4000 purgeable + 100000 wired + 50000 compressor.
	if n, ok := UsedFromVMStat(vmStat); !ok || n != 386000*16384 {
		t.Errorf("got %d, %v", n, ok)
	}
	// A missing line must not read as less memory in use.
	for _, line := range []string{"page size of", "Anonymous pages:", "Pages purgeable:", "Pages wired down:", "Pages occupied by compressor:"} {
		if n, ok := UsedFromVMStat(strings.Replace(vmStat, line, "x", 1)); ok {
			t.Errorf("without %q: got %d", line, n)
		}
	}
}

func TestLinuxMemoryUseLeavesOutFileCache(t *testing.T) {
	const info = "MemTotal:       8000 kB\nMemFree:         500 kB\nMemAvailable:   5000 kB\nCached:         4500 kB\n"
	if n, ok := UsedFromMeminfo(info); !ok || n != 3000*1024 {
		t.Errorf("got %d, %v", n, ok)
	}
	for _, bad := range []string{"", "MemTotal: 8000 kB\n", "MemTotal: 10 kB\nMemAvailable: 20 kB\n"} {
		if n, ok := UsedFromMeminfo(bad); ok {
			t.Errorf("%q: got %d", bad, n)
		}
	}
}

func TestThisDeviceReportsItsMemoryUse(t *testing.T) {
	h := NewHostRepository("")
	if n, ok := h.MemoryUsedBytes(t.Context()); !ok || n == 0 || n >= h.RAMBytes() {
		t.Errorf("got %d of %d, %v", n, h.RAMBytes(), ok)
	}
}
