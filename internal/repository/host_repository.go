package repository

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/william-dwe/hivellama/internal/entity"
)

// HostRepository answers questions about the machine the worker runs on.
type HostRepository interface {
	RAMBytes() uint64
	// MemoryUsedBytes leaves out file cache, which the system gives back on demand.
	MemoryUsedBytes(ctx context.Context) (n uint64, known bool)
	// FreeDiskBytes is what is left on the disk that holds the models; known is
	// false when it could not be read.
	FreeDiskBytes() (n uint64, known bool)
	// Exposure says how Ollama on port can be reached from other machines, or "".
	Exposure(ctx context.Context, port string) string
}

type HostRepositoryImpl struct{ modelsDir string }

// NewHostRepository takes the folder models are stored in, or "" for Ollama's.
func NewHostRepository(modelsDir string) *HostRepositoryImpl {
	return &HostRepositoryImpl{modelsDir: modelsDir}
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

func (r HostRepositoryImpl) FreeDiskBytes() (uint64, bool) {
	dir := r.modelsDir
	if dir == "" {
		dir = os.Getenv("OLLAMA_MODELS")
	}
	if dir == "" {
		home, _ := os.UserHomeDir()
		dir = filepath.Join(home, ".ollama")
		if _, err := os.Stat(dir); err != nil {
			dir = home
		}
	}
	// Before the first download the folder may not exist yet.
	for _, err := os.Stat(dir); err != nil && dir != filepath.Dir(dir); _, err = os.Stat(dir) {
		dir = filepath.Dir(dir)
	}
	var st syscall.Statfs_t
	if syscall.Statfs(dir, &st) != nil {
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
