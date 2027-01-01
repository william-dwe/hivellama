package usecase

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/william-dwe/hivellama/internal/entity"
	"github.com/william-dwe/hivellama/internal/repository"
)

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

type oneModelHub struct{ reports chan entity.Report }

func (h oneModelHub) Checkin(_ context.Context, r entity.Report) (entity.CheckinReply, error) {
	h.reports <- r
	return entity.CheckinReply{Models: []entity.Assignment{{Name: "qwen"}}}, nil
}

type closedHost struct{}

func (closedHost) RAMBytes() uint64                               { return 48e9 }
func (closedHost) MemoryUsedBytes(context.Context) (uint64, bool) { return 0, false }
func (closedHost) FreeDiskBytes() (uint64, bool)                  { return 100e9, true }
func (closedHost) GuessesDisk() bool                              { return false }
func (closedHost) UnifiedMemory() bool                            { return false }
func (closedHost) LocateModels(string) bool                       { return true }
func (closedHost) PartialBytes(string) uint64                     { return 0 }
func (closedHost) Exposure(context.Context, string) string        { return "" }

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for range 500 {
		if ok() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("never: " + what)
}

// pull runs a worker whose Ollama answers a pull with h.
func pull(t *testing.T, h http.HandlerFunc) (*WorkerUsecaseImpl, oneModelHub, *syncBuffer, context.CancelFunc) {
	t.Helper()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/pull" {
			h(w, r)
			return
		}
		io.WriteString(w, `{}`)
	}))
	t.Cleanup(s.Close)
	out := &syncBuffer{}
	c := repository.NewConsole(out)
	old := log.Writer()
	log.SetOutput(c)
	t.Cleanup(func() { log.SetOutput(old) })
	hub := oneModelHub{make(chan entity.Report, 10)}
	u := NewWorkerUsecase(WorkerConfig{Ollama: repository.NewOllamaRepository(s.URL), Hub: hub, Host: closedHost{}, Console: c})
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	if err := u.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	<-hub.reports
	return u, hub, out, cancel
}

func TestModelDownloadShowsProgress(t *testing.T) {
	finish := make(chan struct{})
	u, hub, out, _ := pull(t, func(w http.ResponseWriter, _ *http.Request) {
		io.WriteString(w, `{"status":"pulling abc","total":4000000000,"completed":1000000000}`+"\n")
		w.(http.Flusher).Flush()
		<-finish
		io.WriteString(w, `{"status":"success"}`+"\n")
	})
	eventually(t, "a progress line", func() bool { return strings.Contains(out.String(), "model qwen: 25%, 1.0 GB of 4.0 GB") })
	// The hub still gets what it got before.
	if err := u.Sync(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := (<-hub.reports).Pulling["qwen"]; got != "pulling abc 25%" {
		t.Errorf("reported %q", got)
	}
	close(finish)
	eventually(t, "the end", func() bool { return strings.Contains(out.String(), "downloaded") })
}

func TestModelDownloadFailureSaysWhatIsNext(t *testing.T) {
	_, _, out, _ := pull(t, func(w http.ResponseWriter, _ *http.Request) {
		io.WriteString(w, `{"error":"connection reset"}`+"\n")
	})
	eventually(t, "the failure", func() bool {
		return strings.Contains(out.String(), "connection reset") && strings.Contains(out.String(), "retry_in=5m0s")
	})
}

func TestStoppingTheWorkerIsNotADownloadFailure(t *testing.T) {
	started := make(chan error, 1)
	_, _, out, cancel := pull(t, func(w http.ResponseWriter, r *http.Request) {
		w.(http.Flusher).Flush()
		started <- errors.New("started")
		<-r.Context().Done()
	})
	<-started
	cancel()
	eventually(t, "the end", func() bool { return strings.Contains(out.String(), "download stopped") })
	if strings.Contains(out.String(), "download failed") {
		t.Errorf("log: %s", out)
	}
}
