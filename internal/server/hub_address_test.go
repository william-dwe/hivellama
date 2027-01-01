package server

import (
	"context"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/william-dwe/hivellama/internal/dnstest"
)

// A name that is in the tailnet when it is first looked up, and then is this machine,
// where a server waits for a request it must not get.
func movedHub(t *testing.T) (base string, lookups, hits *atomic.Int32) {
	lookups, hits = &atomic.Int32{}, &atomic.Int32{}
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.Header().Set("WWW-Authenticate", `Basic realm="hivellama"`)
		w.WriteHeader(401)
	}))
	t.Cleanup(s.Close)
	dnstest.Answer(t, func() []string {
		if lookups.Add(1) == 1 {
			return []string{"100.64.0.1"}
		}
		return []string{"127.0.0.1"}
	})
	u, err := url.Parse(s.URL)
	if err != nil {
		t.Fatal(err)
	}
	return "http://hub.test.:" + u.Port(), lookups, hits
}

func TestCheckHubChecksTheConnection(t *testing.T) {
	base, lookups, hits := movedHub(t)
	err := CheckHub(t.Context(), base)
	if err == nil || !strings.Contains(err.Error(), "not a Tailscale address") || lookups.Load() != 2 || hits.Load() != 0 {
		t.Errorf("%v, %d lookups, %d requests", err, lookups.Load(), hits.Load())
	}
}

func TestRunWorkerChecksTheConnection(t *testing.T) {
	base, lookups, hits := movedHub(t)
	ollama := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, `{}`) }))
	defer ollama.Close()
	old := log.Writer()
	defer log.SetOutput(old)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- RunWorker(ctx, WorkerOptions{Name: "alpha", HubURL: base, Key: "secret", OllamaURL: ollama.URL,
			Address: "100.64.0.9", Port: 11500, KeepUnused: -1,
			listen: func(string, string) (net.Listener, error) { return net.Listen("tcp", "127.0.0.1:0") }})
	}()
	for end := time.Now().Add(20 * time.Second); lookups.Load() < 2 && time.Now().Before(end); {
		time.Sleep(10 * time.Millisecond)
	}
	cancel() // it tells the hub that it stops, so it has tried again by the time it returns
	if err := <-done; err != nil || lookups.Load() < 2 || hits.Load() != 0 {
		t.Errorf("%v, %d lookups, %d requests", err, lookups.Load(), hits.Load())
	}
}
