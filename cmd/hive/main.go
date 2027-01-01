// Command hive runs the Hivellama hub or a worker.
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"golang.org/x/term"

	"github.com/william-dwe/hivellama"
	"github.com/william-dwe/hivellama/internal/entity"
	"github.com/william-dwe/hivellama/internal/repository"
	"github.com/william-dwe/hivellama/internal/server"
)

const usage = `usage:
  hive hub serve
  hive hub add-worker <name> | remove-worker <name>
  hive hub client-key | admin-key | viewer-key
  hive worker up|config [--hub <URL of the hub>] [--name <name>]
       [--max-memory <GB>] [--max-disk <GB>] [--max-parallel <n>]
       [--keep-unused <10m|never>]
       [--port 11500] [--ollama <URL of your own Ollama>]
  hive worker check --hub <URL of the hub>
  hive version | licenses`

func env(name, fallback string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return fallback
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "hive:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) error {
	if len(args) == 1 && args[0] == "licenses" {
		_, err := fmt.Print(hivellama.Licenses)
		return err
	}
	if len(args) == 1 && args[0] == "version" {
		_, err := fmt.Println(entity.Version)
		return err
	}
	if len(args) < 2 {
		return errors.New(usage)
	}
	keys := env("HIVE_KEYS", "data/hub/keys.json")
	switch args[0] + " " + args[1] {
	case "hub serve":
		return server.RunHub(ctx, server.HubOptions{
			ConfigPath: env("HIVE_CONFIG", "config/hive.yaml"), KeysPath: keys,
			Listen: os.Getenv("HIVE_LISTEN"), DistDir: env("HIVE_DIST", "dist"), InContainer: os.Getenv("HIVE_CONTAINER") == "1",
			TrustedProxies: os.Getenv("HIVE_TRUSTED_PROXIES"),
		})
	case "hub add-worker", "hub remove-worker":
		if len(args) != 3 {
			return errors.New(usage)
		}
		if args[1] == "remove-worker" {
			return server.NewAdmin(keys).RemoveWorker(args[2])
		}
		key, err := server.NewAdmin(keys).AddWorker(args[2])
		if err == nil {
			fmt.Printf("Key for %s, shown once:\n%s\n", args[2], key)
		}
		return err
	case "hub client-key", "hub admin-key", "hub viewer-key":
		admin := server.NewAdmin(keys)
		if err := admin.Init(); err != nil {
			return err
		}
		get := admin.ClientKey
		switch args[1] {
		case "admin-key":
			get = admin.AdminKey
		case "viewer-key":
			get = admin.ViewerKey
		}
		key, err := get()
		if err == nil {
			fmt.Println(key)
		}
		return err
	case "worker up":
		return worker(ctx, args[2:], true)
	case "worker config":
		return worker(ctx, args[2:], false)
	case "worker check":
		f := flag.NewFlagSet("check", flag.ContinueOnError)
		hub := f.String("hub", "", "hub URL")
		if err := f.Parse(args[2:]); err != nil {
			return err
		}
		return server.CheckHub(ctx, strings.TrimSuffix(*hub, "/"))
	}
	return errors.New(usage)
}

type workerFile struct {
	Name   string `json:"name"`
	Hub    string `json:"hub"`
	Ollama string `json:"ollama"` // "" means Hivellama runs its own
	Port   uint16 `json:"port"`

	MaxMemoryGB float64 `json:"max_memory_gb"` // 0 means 70% of RAM
	MaxDiskGB   float64 `json:"max_disk_gb"`
	MaxParallel int     `json:"max_parallel"`
	KeepUnused  string  `json:"keep_unused"` // a duration, or "never"
}

// worker saves settings and the key, so later runs need no arguments, then
// runs the worker unless only configuring.
func worker(ctx context.Context, args []string, run bool) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	dir := env("HIVE_HOME", filepath.Join(home, ".config", "hivellama"))
	host, _ := os.Hostname()
	host, _, _ = strings.Cut(strings.ToLower(host), ".")
	cfg := workerFile{Name: host, Port: 11500, MaxDiskGB: 50, MaxParallel: 2, KeepUnused: "10m"}
	if runtime.GOOS != "darwin" {
		cfg.Ollama = "http://127.0.0.1:11434"
	}
	cfgPath, keyPath := filepath.Join(dir, "worker.json"), filepath.Join(dir, "worker.key")
	if b, err := os.ReadFile(cfgPath); err == nil {
		if err := json.Unmarshal(b, &cfg); err != nil {
			return fmt.Errorf("%s: %w", cfgPath, err)
		}
	}
	f := flag.NewFlagSet("worker", flag.ContinueOnError)
	f.StringVar(&cfg.Name, "name", cfg.Name, "name given to add-worker on the hub")
	f.StringVar(&cfg.Hub, "hub", cfg.Hub, "hub URL")
	f.StringVar(&cfg.Ollama, "ollama", cfg.Ollama, `your own Ollama's URL; "" on a Mac runs one for you`)
	f.Float64Var(&cfg.MaxMemoryGB, "max-memory", cfg.MaxMemoryGB, "largest model to accept, GB (0: 70% of RAM)")
	f.Float64Var(&cfg.MaxDiskGB, "max-disk", cfg.MaxDiskGB, "space for models, GB")
	f.IntVar(&cfg.MaxParallel, "max-parallel", cfg.MaxParallel, "requests at once")
	f.StringVar(&cfg.KeepUnused, "keep-unused", cfg.KeepUnused, `delete a model this long after it is unassigned, or "never"`)
	port := f.Uint("port", uint(cfg.Port), "worker port")
	if err := f.Parse(args); err != nil {
		return err
	}
	if *port == 0 || *port > 65535 {
		return errors.New("invalid port")
	}
	if cfg.MaxMemoryGB < 0 || cfg.MaxDiskGB <= 0 || cfg.MaxParallel < 1 {
		return errors.New("limits must be positive")
	}
	cfg.Port = uint16(*port)
	keepUnused := time.Duration(-1)
	if cfg.KeepUnused != "never" {
		if keepUnused, err = time.ParseDuration(cfg.KeepUnused); err != nil || keepUnused < 0 {
			return errors.New(`--keep-unused must be a duration such as 10m or 24h, or "never"`)
		}
	}
	// Set by the Linux container, which brings its own Ollama.
	if v := os.Getenv("HIVE_OLLAMA"); v != "" {
		cfg.Ollama = v
	}
	if cfg.Ollama == "" && runtime.GOOS != "darwin" {
		return errors.New("only a Mac worker runs Ollama itself: pass --ollama")
	}
	cfg.Hub = strings.TrimSuffix(cfg.Hub, "/")
	if cfg.Hub == "" || !entity.ValidWorkerName(cfg.Name) {
		return errors.New("need --hub, and a --name of lowercase letters, digits and dashes")
	}
	key, err := workerKey(keyPath, cfg.Name)
	if err != nil {
		return err
	}
	b, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	if err := repository.WriteSecret(cfgPath, b); err != nil {
		return err
	}
	if !run {
		return nil
	}
	limits := entity.Limits{
		MaxMemoryBytes: uint64(cfg.MaxMemoryGB * 1e9),
		MaxDiskBytes:   uint64(cfg.MaxDiskGB * 1e9),
		MaxParallel:    cfg.MaxParallel,
	}
	if limits.MaxMemoryBytes == 0 {
		limits.MaxMemoryBytes = repository.NewHostRepository("").RAMBytes() / 10 * 7
	}
	return server.RunWorker(ctx, server.WorkerOptions{
		Name: cfg.Name, HubURL: cfg.Hub, Key: key, Port: cfg.Port, Limits: limits,
		OllamaURL: cfg.Ollama, ManagedPort: 11501, RuntimeDir: filepath.Join(home, ".hivellama"),
		Address:         os.Getenv("HIVE_ADDRESS"),
		DedicatedOllama: os.Getenv("HIVE_OLLAMA_DEDICATED") == "1", KeepUnused: keepUnused,
	})
}

func workerKey(path, name string) (string, error) {
	b, err := os.ReadFile(path)
	if err == nil {
		return strings.TrimSpace(string(b)), nil
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	fmt.Fprintf(os.Stderr, "Paste the key for %q (from `./hive hub add-worker %s`): ", name, name)
	var key string
	if fd := int(os.Stdin.Fd()); term.IsTerminal(fd) {
		raw, err := term.ReadPassword(fd)
		fmt.Fprintln(os.Stderr)
		if err != nil {
			return "", err
		}
		key = string(raw)
	} else {
		key, _ = bufio.NewReader(os.Stdin).ReadString('\n')
	}
	if key = strings.TrimSpace(key); key == "" {
		return "", errors.New("no key given")
	}
	return key, repository.WriteSecret(path, []byte(key+"\n"))
}
