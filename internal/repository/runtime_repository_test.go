package repository

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

// release is an Ollama archive whose program exits at once.
func release(t *testing.T) []byte {
	t.Helper()
	var b bytes.Buffer
	z := gzip.NewWriter(&b)
	w := tar.NewWriter(z)
	filler := make([]byte, 100_000)
	rand.Read(filler)
	for name, body := range map[string][]byte{"ollama": []byte("#!/bin/sh\nexit 3\n"), "filler": filler} {
		w.WriteHeader(&tar.Header{Name: name, Mode: 0o755, Size: int64(len(body))})
		w.Write(body)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	z.Close()
	return b.Bytes()
}

// runtimeFrom is a runtime that downloads from h, with short waits.
func runtimeFrom(t *testing.T, width int, archive []byte, h http.HandlerFunc) (*RuntimeRepositoryImpl, *recorder) {
	t.Helper()
	s := httptest.NewServer(h)
	t.Cleanup(s.Close)
	c, out := console(t, width)
	c.tick, c.quiet = 5*time.Millisecond, 50*time.Millisecond
	sum := sha256.Sum256(archive)
	r := NewRuntimeRepository(t.TempDir(), c)
	r.url, r.sum, r.giveUp = s.URL, hex.EncodeToString(sum[:]), 300*time.Millisecond
	return r, out
}

// slowly sends b in ten pieces.
func slowly(w http.ResponseWriter, b []byte) {
	for i := range 10 {
		w.Write(b[len(b)*i/10 : len(b)*(i+1)/10])
		w.(http.Flusher).Flush()
		time.Sleep(20 * time.Millisecond)
	}
}

func empty(t *testing.T, r *RuntimeRepositoryImpl) {
	t.Helper()
	if left, _ := os.ReadDir(r.dir); len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}
}

func TestInstallShowsEachStep(t *testing.T) {
	archive := release(t)
	for _, sized := range []bool{true, false} {
		r, out := runtimeFrom(t, 80, archive, func(w http.ResponseWriter, _ *http.Request) {
			if sized {
				w.Header().Set("Content-Length", strconv.Itoa(len(archive)))
			}
			slowly(w, archive)
		})
		_, err := r.Start(t.Context(), 1, 1)
		if err == nil || !strings.Contains(err.Error(), "stopped while starting") {
			t.Fatal(err)
		}
		at := 0
		for _, step := range []string{"downloading Ollama", "Ollama: ", "/s", "downloaded Ollama", "unpacking Ollama", "starting Ollama"} {
			i := strings.Index(out.String()[at:], step)
			if i < 0 {
				t.Fatalf("sized %v: no %q after byte %d of %q", sized, step, at, out)
			}
			at += i
		}
		if strings.Contains(out.String(), "%") != sized {
			t.Errorf("sized %v: %q", sized, out)
		}
	}
}

func TestInstallFailsClearly(t *testing.T) {
	archive := release(t)
	half := func(w http.ResponseWriter) {
		w.Header().Set("Content-Length", strconv.Itoa(len(archive)))
		w.Write(archive[:len(archive)/2])
		w.(http.Flusher).Flush()
	}
	for name, c := range map[string]struct {
		serve http.HandlerFunc
		want  string
	}{
		"dropped":  {func(w http.ResponseWriter, _ *http.Request) { half(w); panic(http.ErrAbortHandler) }, "unexpected EOF"},
		"stalled":  {func(w http.ResponseWriter, r *http.Request) { half(w); <-r.Context().Done() }, "no data for 300ms"},
		"no reply": {func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() }, "no data for 300ms"},
		"tampered": {func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("tampered")) }, "checksum"},
		"missing":  {func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(404) }, "404"},
	} {
		t.Run(name, func(t *testing.T) {
			r, out := runtimeFrom(t, 0, archive, c.serve)
			_, err := r.install(t.Context())
			if err == nil || !strings.Contains(err.Error(), c.want) || !strings.Contains(err.Error(), "./hive worker up") {
				t.Errorf("error: %v", err)
			}
			if c.want == "no data for 300ms" && !strings.Contains(out.String(), "still trying") {
				t.Errorf("did not say it was stalled: %s", out)
			}
			empty(t, r)
		})
	}
}

func TestInstallAfterAnInterruptedDownload(t *testing.T) {
	archive := release(t)
	started, stall := make(chan struct{}), true
	r, out := runtimeFrom(t, 80, archive, func(w http.ResponseWriter, req *http.Request) {
		if req.Header.Get("Range") != "" {
			t.Error("tried to resume")
		}
		if !stall {
			w.Write(archive)
			return
		}
		w.Write(archive[:1000])
		w.(http.Flusher).Flush()
		close(started)
		<-req.Context().Done()
	})
	ctx, cancel := context.WithCancel(t.Context())
	go func() { <-started; cancel() }()
	_, err := r.install(ctx)
	if err == nil || !strings.Contains(err.Error(), "stopped") || strings.Contains(err.Error(), "internet") {
		t.Errorf("error: %v", err)
	}
	if got := last(screen(out.String(), 80)); got != "" {
		t.Errorf("left on the line: %q", got)
	}
	empty(t, r)
	stall = false
	if bin, err := r.install(t.Context()); err != nil {
		t.Fatal(err)
	} else if _, err := os.Stat(bin); err != nil {
		t.Fatal(err)
	}
}
