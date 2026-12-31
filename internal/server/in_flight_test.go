package server

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

// running waits until the overview counts these requests per worker.
func (r *routingRig) running(want map[string]int) {
	r.t.Helper()
	var got map[string]int
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		got = map[string]int{}
		same := true
		for _, w := range r.overview().Workers {
			got[w.Name] = w.InFlight
			same = same && got[w.Name] == want[w.Name]
		}
		if same {
			return
		}
	}
	r.t.Fatalf("running: %v, want %v", got, want)
}

// The overview counts a request from when it is sent to a worker until its
// reply has ended, however the worker was chosen.
func TestOverviewCountsRunningRequests(t *testing.T) {
	for _, routed := range []bool{false, true} {
		r := newRoutingRig(t, 0)
		if routed {
			r.save("qwen", "fallback", "alpha", "beta", "gamma")
		}
		if _, body := r.api("GET", "/overview", ""); strings.Count(body, `"in_flight":0`) != 3 {
			t.Errorf("at rest: %s", body)
		}
		finish := make(chan struct{})
		slow := func(w http.ResponseWriter, req *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			io.WriteString(w, textChunk)
			http.NewResponseController(w).Flush()
			select {
			case <-finish:
				io.WriteString(w, stopChunk+doneChunk)
			case <-req.Context().Done():
			}
		}
		r.script("alpha", slow)
		body := `{"model":"qwen","stream":true}`

		first := r.open(context.Background(), chatURL, body)
		r.running(map[string]int{"alpha": 1})
		if routed { // the default would pick an idle worker next
			ctx, leave := context.WithCancel(context.Background())
			second := r.open(ctx, chatURL, body)
			r.running(map[string]int{"alpha": 2})
			leave() // a client that leaves no longer counts
			second.Body.Close()
			r.running(map[string]int{"alpha": 1})
		}
		close(finish)
		io.Copy(io.Discard, first.Body)
		first.Body.Close()
		r.running(map[string]int{})
	}
}

// A worker that failed does not keep the request the next one answered.
func TestOverviewDoesNotCountFailedAttempts(t *testing.T) {
	r := newRoutingRig(t, 0)
	r.save("qwen", "fallback", "alpha", "beta", "gamma")
	r.script("alpha", status(500))
	finish := make(chan struct{})
	r.script("beta", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, textChunk)
		http.NewResponseController(w).Flush()
		<-finish
		io.WriteString(w, stopChunk+doneChunk)
	})
	res := r.open(context.Background(), chatURL, `{"model":"qwen","stream":true}`)
	r.running(map[string]int{"beta": 1})
	close(finish)
	io.Copy(io.Discard, res.Body)
	res.Body.Close()
	r.running(map[string]int{})
}
