package server

import (
	"bytes"
	"context"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/william-dwe/hivellama/internal/entity"
	"github.com/william-dwe/hivellama/internal/repository"
	"github.com/william-dwe/hivellama/internal/usecase"
)

type logged struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *logged) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *logged) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// slowToStop is an Ollama whose download takes a moment to end.
type slowToStop struct {
	repository.OllamaRepository
	started chan struct{}
}

func (o slowToStop) Pull(ctx context.Context, _ string, _ func(string, uint64, uint64)) error {
	close(o.started)
	<-ctx.Done()
	time.Sleep(200 * time.Millisecond)
	return ctx.Err()
}

// A download still running when the worker exits would draw over the shell.
func TestWorkerEndsItsDownloadBeforeItExits(t *testing.T) {
	for _, why := range []string{"Ctrl+C", "Ollama stopped", "server failed"} {
		t.Run(why, func(t *testing.T) {
			ollama := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, `{}`) }))
			defer ollama.Close()
			out, old := &logged{}, log.Writer()
			console := repository.NewConsole(out)
			log.SetOutput(console)
			defer log.SetOutput(old)
			o := slowToStop{repository.NewOllamaRepository(ollama.URL), make(chan struct{})}
			w := usecase.NewWorkerUsecase(usecase.WorkerConfig{Ollama: o, Host: &host{}, Console: console,
				Hub: fixedHub{Models: []entity.Assignment{{Name: "qwen"}}}})
			l, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			exited, done := make(chan error, 1), make(chan struct{})
			go func() { work(ctx, w, l, exited); close(done) }()
			<-o.started
			switch why {
			case "Ctrl+C":
				cancel()
			case "Ollama stopped":
				exited <- io.EOF
			default:
				l.Close()
			}
			<-done
			if !strings.Contains(out.String(), "download stopped") {
				t.Errorf("exited during the download: %s", out)
			}
		})
	}
}
