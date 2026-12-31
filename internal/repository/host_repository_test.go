package repository

import (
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
