package repository

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"
	"time"
)

// The Ollama that a Mac worker downloads and runs. Update all three together,
// from the release's published checksums.
const (
	ollamaVersion = "v0.40.26"
	ollamaURL     = "https://github.com/ollama/ollama/releases/download/" + ollamaVersion + "/ollama-darwin.tgz"
	ollamaSHA256  = "9398294c675959cbe0e01aa87682dc01efd36a38d307eaa7ce1ba4bae040ab3c"
)

// RuntimeRepository provides an Ollama that Hivellama owns.
type RuntimeRepository interface {
	// Start installs Ollama if needed and runs it until ctx ends. The channel
	// gets its exit.
	Start(ctx context.Context, port, parallel int) (<-chan error, error)
	ModelsDir() string
}

type RuntimeRepositoryImpl struct {
	dir, url, sum string
	giveUp        time.Duration // how long a download may go without data
	console       *Console
}

func NewRuntimeRepository(dir string, c *Console) *RuntimeRepositoryImpl {
	return &RuntimeRepositoryImpl{dir: dir, url: ollamaURL, sum: ollamaSHA256, giveUp: 5 * time.Minute, console: c}
}

func (r *RuntimeRepositoryImpl) ModelsDir() string { return filepath.Join(r.dir, "models") }

func (r *RuntimeRepositoryImpl) install(ctx context.Context) (string, error) {
	home := filepath.Join(r.dir, "ollama-"+ollamaVersion)
	bin := filepath.Join(home, "ollama")
	if _, err := os.Stat(bin); err == nil {
		return bin, nil
	}
	if err := os.MkdirAll(r.dir, 0o700); err != nil {
		return "", err
	}
	tmp, err := os.MkdirTemp(r.dir, ".install-*")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmp)
	archive := filepath.Join(tmp, "ollama.tgz")
	if err := r.download(ctx, archive); err != nil {
		return "", err
	}
	slog.Info("unpacking Ollama")
	out := filepath.Join(tmp, "out")
	if err := os.Mkdir(out, 0o700); err != nil {
		return "", err
	}
	if msg, err := exec.CommandContext(ctx, "tar", "-xzf", archive, "-C", out).CombinedOutput(); err != nil {
		if ctx.Err() != nil {
			return "", errors.New("stopped while unpacking Ollama")
		}
		return "", fmt.Errorf("unpack Ollama: %w: %s", err, msg)
	}
	if _, err := os.Stat(filepath.Join(out, "ollama")); err != nil {
		return "", errors.New("the Ollama download has no ollama program at its top level")
	}
	if err := os.RemoveAll(home); err != nil {
		return "", err
	}
	return bin, os.Rename(out, home)
}

func (r *RuntimeRepositoryImpl) download(ctx context.Context, path string) error {
	slog.Info("downloading Ollama " + ollamaVersion + " (first run only)")
	progress := r.console.Track("Ollama")
	err := Download(ctx, r.url, path, r.sum, r.giveUp, func(done, total uint64) { progress.Update("", done, total) })
	progress.Stop()
	switch {
	case ctx.Err() != nil:
		return errors.New("stopped during the Ollama download: the next run starts it again")
	case err != nil:
		return fmt.Errorf("the Ollama download failed: %w\nCheck the internet connection and the free disk space, then run ./hive worker up again. The download starts from the beginning", err)
	}
	slog.Info("downloaded Ollama")
	return nil
}

// Download saves url to path only if it has the expected SHA-256. It gives up
// after going that long without data. progress gets a total of 0 if the server
// does not say the size.
func Download(ctx context.Context, url, path, sum string, giveUp time.Duration, progress func(done, total uint64)) error {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	idle := time.AfterFunc(giveUp, func() { cancel(fmt.Errorf("no data for %s", giveUp)) })
	defer idle.Stop()
	err := fetch(ctx, url, path, sum, func(done, total uint64) {
		idle.Reset(giveUp)
		progress(done, total)
	})
	if err != nil && ctx.Err() != nil {
		return context.Cause(ctx)
	}
	return err
}

// counter reports how much was written to it.
type counter struct {
	done, total uint64
	progress    func(done, total uint64)
}

func (c *counter) Write(p []byte) (int, error) {
	c.done += uint64(len(p))
	c.progress(c.done, c.total)
	return len(p), nil
}

func fetch(ctx context.Context, url, path, sum string, progress func(done, total uint64)) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("download %s: %s", url, res.Status)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	h := sha256.New()
	count := &counter{total: uint64(max(res.ContentLength, 0)), progress: progress}
	progress(0, count.total)
	_, err = io.Copy(io.MultiWriter(f, h, count), res.Body)
	if err = errors.Join(err, f.Close()); err == nil && hex.EncodeToString(h.Sum(nil)) != sum {
		err = fmt.Errorf("checksum of %s does not match", url)
	}
	if err != nil {
		if rm := os.Remove(path); rm != nil && !errors.Is(rm, fs.ErrNotExist) {
			return errors.Join(err, rm)
		}
	}
	return err
}

func (r *RuntimeRepositoryImpl) Start(ctx context.Context, port, parallel int) (<-chan error, error) {
	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	// Never adopt whatever else is already there.
	if c, err := net.DialTimeout("tcp", addr, time.Second); err == nil {
		c.Close()
		return nil, fmt.Errorf("something is already listening on %s", addr)
	}
	bin, err := r.install(ctx)
	if err != nil {
		return nil, err
	}
	slog.Info("starting Ollama (this can take a minute)")
	log, err := os.OpenFile(filepath.Join(r.dir, "ollama.log"), os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, bin, "serve")
	// A short environment, so the user's own OLLAMA_* settings don't apply.
	cmd.Env = []string{
		"HOME=" + os.Getenv("HOME"), "PATH=/usr/bin:/bin:/usr/sbin:/sbin", "TMPDIR=" + os.TempDir(),
		"OLLAMA_HOST=" + addr, "OLLAMA_MODELS=" + r.ModelsDir(), "OLLAMA_NO_CLOUD=1",
		"OLLAMA_NUM_PARALLEL=" + strconv.Itoa(max(parallel, 1)),
	}
	cmd.Stdout, cmd.Stderr = log, log
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
	cmd.WaitDelay = 10 * time.Second
	if err := cmd.Start(); err != nil {
		log.Close()
		return nil, err
	}
	exited := make(chan error, 1)
	go func() {
		defer log.Close()
		exited <- cmd.Wait()
		close(exited)
	}()
	for deadline := time.Now().Add(60 * time.Second); time.Now().Before(deadline); time.Sleep(200 * time.Millisecond) {
		if c, err := net.DialTimeout("tcp", addr, time.Second); err == nil {
			c.Close()
			return exited, nil
		}
		select {
		case err := <-exited:
			return nil, fmt.Errorf("Ollama stopped while starting (%v): see %s", err, log.Name())
		case <-ctx.Done():
			return nil, ctx.Err()
		default:
		}
	}
	return nil, fmt.Errorf("Ollama did not start: see %s", log.Name())
}
