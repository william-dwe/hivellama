package repository

import (
	"context"
	"errors"
	"io/fs"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/william-dwe/hivellama/internal/entity"
)

// HostRepository answers questions about the machine the worker runs on.
type HostRepository interface {
	RAMBytes() uint64
	// MemoryUsedBytes leaves out file cache, which the system gives back on demand.
	MemoryUsedBytes(ctx context.Context) (n uint64, known bool)
	// UnifiedMemory says that the GPU's memory is the device's own, as on a Mac.
	UnifiedMemory() bool
	// FreeDiskBytes is what is left on the disk that holds the models; known is
	// false when it could not be read.
	FreeDiskBytes() (n uint64, known bool)
	// GuessesDisk says that the models may be on another disk than the one
	// FreeDiskBytes reads.
	GuessesDisk() bool
	// LocateModels ends the guessing with a model's file, if this machine has it.
	LocateModels(file string) bool
	// PartialBytes is the space an unfinished download takes. part is the start of
	// a file's digest, or "model" for a download of many files at once; then the
	// finished ones are not counted. Finding the file ends the guessing too.
	PartialBytes(part string) uint64
	// Exposure says how Ollama on port can be reached from other machines, or "".
	Exposure(ctx context.Context, port string) string
}

type HostRepositoryImpl struct {
	modelsDir string
	found     *atomic.Pointer[string] // the folder Ollama was seen to use
}

// NewHostRepository takes the folder models are stored in, or "" for Ollama's.
func NewHostRepository(modelsDir string) *HostRepositoryImpl {
	return &HostRepositoryImpl{modelsDir: modelsDir, found: &atomic.Pointer[string]{}}
}

func (HostRepositoryImpl) RAMBytes() uint64 {
	if runtime.GOOS == "darwin" {
		out, err := exec.Command("/usr/sbin/sysctl", "-n", "hw.memsize").Output()
		if err != nil {
			return 0
		}
		n, _ := strconv.ParseUint(strings.TrimSpace(string(out)), 10, 64)
		return n
	}
	b, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return 0
	}
	for _, line := range strings.Split(string(b), "\n") {
		if f := strings.Fields(line); len(f) > 1 && f[0] == "MemTotal:" {
			n, _ := strconv.ParseUint(f[1], 10, 64)
			return n * 1024
		}
	}
	return 0
}

// UnifiedMemory is true on a Mac: Hivellama's Macs are Apple Silicon.
func (HostRepositoryImpl) UnifiedMemory() bool { return runtime.GOOS == "darwin" }

// MemoryUsedBytes reads the whole device, also from inside a container.
func (HostRepositoryImpl) MemoryUsedBytes(ctx context.Context) (uint64, bool) {
	if runtime.GOOS == "darwin" {
		ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		out, err := exec.CommandContext(ctx, "/usr/bin/vm_stat").Output()
		if err != nil {
			return 0, false
		}
		return UsedFromVMStat(string(out))
	}
	b, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return 0, false
	}
	return UsedFromMeminfo(string(b))
}

// UsedFromVMStat counts what Activity Monitor calls Memory Used: app memory
// (anonymous pages, less those marked purgeable), wired memory, and what the
// compressor occupies. File-backed pages and free pages are not in it.
func UsedFromVMStat(out string) (uint64, bool) {
	_, rest, _ := strings.Cut(out, "page size of ")
	size, _, _ := strings.Cut(rest, " ")
	page, err := strconv.ParseUint(size, 10, 64)
	if err != nil {
		return 0, false
	}
	pages := map[string]uint64{}
	for _, line := range strings.Split(out, "\n") {
		name, value, _ := strings.Cut(line, ":")
		if n, err := strconv.ParseUint(strings.TrimSuffix(strings.TrimSpace(value), "."), 10, 64); err == nil {
			pages[name] = n
		}
	}
	// A line that is missing would silently lower the result.
	for _, name := range []string{"Anonymous pages", "Pages purgeable", "Pages wired down", "Pages occupied by compressor"} {
		if _, ok := pages[name]; !ok {
			return 0, false
		}
	}
	anonymous, purgeable := pages["Anonymous pages"], pages["Pages purgeable"]
	app := anonymous - min(anonymous, purgeable)
	return (app + pages["Pages wired down"] + pages["Pages occupied by compressor"]) * page, true
}

// UsedFromMeminfo is MemTotal less MemAvailable, the kernel's own estimate of
// what programs can still get, file cache included.
func UsedFromMeminfo(info string) (uint64, bool) {
	kb := map[string]uint64{}
	for _, line := range strings.Split(info, "\n") {
		if f := strings.Fields(line); len(f) > 1 {
			kb[f[0]], _ = strconv.ParseUint(f[1], 10, 64)
		}
	}
	total, available := kb["MemTotal:"], kb["MemAvailable:"]
	if available == 0 || available > total {
		return 0, false
	}
	return (total - available) * 1024, true
}

// blobs is the folder of the model files. sure is false for Ollama's default one:
// a user's own Ollama may have been told another, and its API does not say so.
func (r HostRepositoryImpl) blobs() (dir string, sure bool) {
	if found := r.found.Load(); found != nil {
		return *found, true
	}
	dir = r.modelsDir
	if dir == "" {
		dir = os.Getenv("OLLAMA_MODELS")
	}
	if dir != "" {
		return filepath.Join(dir, "blobs"), true
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".ollama", "models", "blobs"), false
}

// existing is dir or the nearest folder above it: before the first download it
// may not exist yet. sure is false if dir exists but may not be looked at.
func existing(dir string) (_ string, sure bool) {
	sure = true
	for {
		_, err := os.Stat(dir)
		if err == nil || dir == filepath.Dir(dir) {
			return dir, sure
		}
		sure = sure && errors.Is(err, fs.ErrNotExist)
		dir = filepath.Dir(dir)
	}
}

func (r HostRepositoryImpl) GuessesDisk() bool {
	dir, sure := r.blobs()
	_, readable := existing(dir)
	return !sure || !readable
}

func (r HostRepositoryImpl) LocateModels(file string) bool {
	if !filepath.IsAbs(file) || !strings.HasPrefix(filepath.Base(file), "sha256-") {
		return false
	}
	if _, err := os.Stat(file); err != nil {
		return false // in a container, or not readable for this user
	}
	dir := filepath.Dir(file)
	r.found.Store(&dir)
	return true
}

var digestStart = regexp.MustCompile(`^[0-9a-f]{12,64}$`)

func (r HostRepositoryImpl) PartialBytes(part string) (n uint64) {
	dir, _ := r.blobs()
	pattern := "sha256-*.tmp"
	if part != "model" {
		if !digestStart.MatchString(part) {
			return 0
		}
		pattern = "sha256-" + part + "*-partial"
	}
	files, _ := filepath.Glob(filepath.Join(dir, pattern))
	for _, file := range files {
		// The file has its full size from the start; the blocks are what is used.
		if st, err := os.Stat(file); err == nil {
			if sys, ok := st.Sys().(*syscall.Stat_t); ok {
				n += uint64(sys.Blocks) * 512
			}
			if part != "model" {
				r.LocateModels(file)
			}
		}
	}
	return n
}

// measured is the folder whose disk FreeDiskBytes reads. For a guess it stays
// Ollama's own folder, as the hub has always been told.
func (r HostRepositoryImpl) measured() string {
	dir, sure := r.blobs()
	if !sure {
		dir = filepath.Dir(filepath.Dir(dir))
	}
	dir, _ = existing(dir)
	return dir
}

func (r HostRepositoryImpl) FreeDiskBytes() (uint64, bool) {
	var st syscall.Statfs_t
	if syscall.Statfs(r.measured(), &st) != nil {
		return 0, false
	}
	return uint64(st.Bavail) * uint64(st.Bsize), true
}

// Exposure tries every non-loopback address, and looks for a Tailscale Serve
// rule, which a local connection test would not see.
func (HostRepositoryImpl) Exposure(ctx context.Context, port string) string {
	addrs, _ := net.InterfaceAddrs()
	d := net.Dialer{Timeout: 500 * time.Millisecond}
	for _, a := range addrs {
		ipn, ok := a.(*net.IPNet)
		if !ok || ipn.IP.IsLoopback() || ipn.IP.IsLinkLocalUnicast() {
			continue
		}
		if c, err := d.DialContext(ctx, "tcp", net.JoinHostPort(ipn.IP.String(), port)); err == nil {
			c.Close()
			return "it listens on " + ipn.IP.String()
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, tailscaleCLI(), "serve", "status", "--json").Output()
	if err == nil && ServesPort(string(out), port) {
		return "a Tailscale Serve rule forwards to it (see `tailscale serve status`)"
	}
	return ""
}

// ServesPort looks for a Serve target ending in the given local port.
func ServesPort(statusJSON, port string) bool {
	for _, host := range []string{"localhost:", "127.0.0.1:", "[::1]:"} {
		for _, end := range []string{`"`, "/"} {
			if strings.Contains(statusJSON, host+port+end) {
				return true
			}
		}
	}
	return false
}

func tailscaleCLI() string {
	if p, err := exec.LookPath("tailscale"); err == nil {
		return p
	}
	return "/Applications/Tailscale.app/Contents/MacOS/Tailscale"
}

// TailnetAddress returns this machine's Tailscale IPv4 address.
func TailnetAddress() (netip.Addr, error) {
	if out, err := exec.Command(tailscaleCLI(), "ip", "-4").Output(); err == nil {
		first, _, _ := strings.Cut(strings.TrimSpace(string(out)), "\n")
		if a, err := netip.ParseAddr(first); err == nil && entity.IsTailnet(a) {
			return a, nil
		}
	}
	return netip.Addr{}, errors.New("no Tailscale address found: is Tailscale up?")
}
