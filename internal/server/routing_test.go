package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/william-dwe/hivellama/internal/entity"
	"github.com/william-dwe/hivellama/internal/handler"
	"github.com/william-dwe/hivellama/internal/repository"
	"github.com/william-dwe/hivellama/internal/repository/file_repository"
	"github.com/william-dwe/hivellama/internal/usecase"
)

const routingModels = `models:
  qwen:  { type: chat,      workers: [alpha, beta, gamma] }
  plain: { type: chat,      workers: [alpha, beta, gamma] }
  embed: { type: embedding, workers: [alpha, beta, gamma] }
`

const (
	roleChunk      = `data: {"choices":[{"delta":{"role":"assistant","content":""}}]}` + "\n\n"
	reasoningChunk = `data: {"choices":[{"delta":{"role":"assistant","content":"","reasoning":"hmm"}}]}` + "\n\n"
	textChunk      = `data: {"choices":[{"delta":{"content":"hi"}}]}` + "\n\n"
	toolChunk      = `data: {"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"name":"f","arguments":"{}"}}]}}]}` + "\n\n"
	stopChunk      = `data: {"choices":[{"delta":{},"finish_reason":"stop"}]}` + "\n\n"
	usageChunk     = `data: {"choices":[],"usage":{"prompt_tokens":7,"completion_tokens":11}}` + "\n\n"
	doneChunk      = "data: [DONE]\n\n"
	wholeReply     = `{"choices":[{"message":{"role":"assistant","content":"hi"}}],"usage":{"prompt_tokens":3,"completion_tokens":5}}`
)

// routingRig is a hub with three scripted workers. start can be called again,
// which restarts the hub on the same data directory.
type routingRig struct {
	t             *testing.T
	dir           string
	hold          time.Duration
	url           string
	admin, client string
	stop          func()
	names         []string
	keys          map[string]string
	to            map[string]string

	mu      sync.Mutex
	scripts map[string]http.HandlerFunc
	calls   []string
}

func newRoutingRig(t *testing.T, hold time.Duration) *routingRig {
	t.Helper()
	r := &routingRig{t: t, dir: t.TempDir(), hold: hold, stop: func() {}, names: []string{"alpha", "beta", "gamma"},
		keys: map[string]string{}, to: map[string]string{}, scripts: map[string]http.HandlerFunc{}}
	if err := os.WriteFile(filepath.Join(r.dir, "hive.yaml"), []byte(routingModels), 0o600); err != nil {
		t.Fatal(err)
	}
	credentials := usecase.NewCredentialUsecase(repository.NewKeyRepository(filepath.Join(r.dir, "keys.json")))
	if err := credentials.Init(); err != nil {
		t.Fatal(err)
	}
	r.admin, _ = credentials.AdminKey()
	r.client, _ = credentials.ClientKey()
	for i, name := range r.names {
		r.keys[name], _ = credentials.AddWorker(name)
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			io.Copy(io.Discard, req.Body) // so that a client leaving is noticed
			if req.URL.Path == "/hive/show" {
				http.NotFound(w, req)
				return
			}
			r.mu.Lock()
			r.calls = append(r.calls, name)
			script := r.scripts[name]
			r.mu.Unlock()
			script(w, req)
		}))
		t.Cleanup(s.Close)
		r.to[r.address(i)] = s.URL
		r.script(name, whole)
	}
	r.start()
	t.Cleanup(func() { r.stop() })
	return r
}

func (r *routingRig) address(i int) string { return fmt.Sprintf("100.64.0.%d:11500", i+1) }

func (r *routingRig) start() {
	r.t.Helper()
	r.stop()
	path := func(name string) string { return filepath.Join(r.dir, name) }
	cfg, err := repository.NewConfigRepository(path("models.yaml"), path("hive.yaml"))
	if err != nil {
		r.t.Fatal(err)
	}
	keys, workers := repository.NewKeyRepository(path("keys.json")), repository.NewWorkerRepository()
	adapters := file_repository.NewAdapterRepository(path("adapters.json"))
	routing := file_repository.NewRoutingRepository(path("routing.json"))
	usage := usecase.NewUsageUsecase(file_repository.NewUsageRepository(path("usage.json")), nil, nil)
	hub := usecase.NewHubUsecase(usecase.HubConfig{Keys: keys, Config: cfg, Workers: workers, Adapters: adapters,
		Routing: routing, Hold: r.hold, Upstream: route{r.to, repository.NewUpstreamRepository()}})
	dashboard := usecase.NewDashboardUsecase(usecase.DashboardConfig{Keys: keys, Config: cfg, Workers: workers,
		AdapterRepo: adapters, RoutingRepo: routing})
	s := httptest.NewServer(HubRoutes(handler.NewHubHandler(hub, usage, r.dir),
		handler.NewAdminHandler(hub, dashboard, usage, usecase.NewJoinHiveUsecase(keys, dashboard, nil))))
	r.stop, r.url = s.Close, s.URL
	for _, name := range r.names {
		r.checkin(name, "")
	}
}

// checkin reports every model as downloaded; extra is more JSON fields.
func (r *routingRig) checkin(name, extra string) {
	r.t.Helper()
	body := `{"name":"` + name + `","address":"` + r.address(slices.Index(r.names, name)) + `","installed":[` +
		`{"name":"qwen:latest","size":1},{"name":"plain:latest","size":1},{"name":"embed:latest","size":1}]` + extra + `}`
	if code, reply, _ := do(r.t, "POST", r.url+"/hive/checkin", r.keys[name], body); code != 200 {
		r.t.Fatalf("check-in: %d %s", code, reply)
	}
}

func (r *routingRig) script(name string, h http.HandlerFunc) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.scripts[name] = h
}

// called returns the workers asked since the last time, in order.
func (r *routingRig) called() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := strings.Join(r.calls, " ")
	r.calls = nil
	return out
}

func (r *routingRig) api(method, path, body string) (int, string) {
	r.t.Helper()
	code, reply, _ := do(r.t, method, r.url+"/hive/api/v1"+path, r.admin, body)
	return code, reply
}

func (r *routingRig) save(model, mode string, workers ...string) {
	r.t.Helper()
	b, _ := json.Marshal(map[string]any{"name": model, "mode": mode, "workers": append([]string{}, workers...)})
	if code, reply := r.api("PUT", "/models/routing", string(b)); code != 204 {
		r.t.Fatalf("save %s: %d %s", b, code, reply)
	}
}

type answer struct {
	status       int
	body, worker string
	err          error // the connection was cut
}

func (r *routingRig) ask(path, body string) answer {
	r.t.Helper()
	res := r.open(context.Background(), path, body)
	defer res.Body.Close()
	b, err := io.ReadAll(res.Body)
	return answer{res.StatusCode, string(b), res.Header.Get("X-Hive-Worker"), err}
}

func (r *routingRig) open(ctx context.Context, path, body string) *http.Response {
	r.t.Helper()
	req, _ := http.NewRequestWithContext(ctx, "POST", r.url+path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+r.client)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		r.t.Fatal(err)
	}
	return res
}

const chatURL = "/v1/chat/completions"

func (r *routingRig) stream(model string) answer {
	r.t.Helper()
	return r.ask(chatURL, `{"model":"`+model+`","stream":true}`)
}

func (r *routingRig) plain(model string) answer {
	r.t.Helper()
	return r.ask(chatURL, `{"model":"`+model+`"}`)
}

// served checks who answered, with 200, and who was asked on the way.
func (r *routingRig) served(a answer, worker, called string) {
	r.t.Helper()
	got := r.called()
	if a.status != 200 || a.err != nil || a.worker != worker || got != called {
		r.t.Errorf("got %d %q from %q (%v), asked %q; want 200 from %q, asked %q", a.status, a.body, a.worker, a.err, got, worker, called)
	}
}

func whole(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	io.WriteString(w, wholeReply)
}

func status(code int) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		fmt.Fprintf(w, `{"error":{"message":"worker says %d"}}`, code)
	}
}

func jsonReply(body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, body)
	}
}

func drop(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) }

// sse streams the chunks; cut then drops the connection.
func sse(cut bool, chunks ...string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		for _, c := range chunks {
			io.WriteString(w, c)
			http.NewResponseController(w).Flush()
		}
		if cut {
			panic(http.ErrAbortHandler)
		}
	}
}

// truncated sends half of a reply that is not streamed.
func truncated(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	io.WriteString(w, wholeReply[:len(wholeReply)/2])
	http.NewResponseController(w).Flush()
	panic(http.ErrAbortHandler)
}

func TestRoutingFallbackOrder(t *testing.T) {
	r := newRoutingRig(t, 0)
	r.checkin("alpha", `,"loaded":["qwen:latest"]`) // the saved order beats a loaded model
	r.save("qwen", "fallback", "gamma", "beta", "alpha")
	r.served(r.plain("qwen"), "gamma", "gamma")
	r.served(r.plain("qwen:latest"), "gamma", "gamma")
	r.script("gamma", status(500))
	r.served(r.plain("qwen"), "beta", "gamma beta")
	r.script("beta", drop)
	r.served(r.plain("qwen"), "alpha", "gamma beta alpha")
}

func TestRoutingWorkersNotInTheOrderGoLastByName(t *testing.T) {
	r := newRoutingRig(t, 0)
	r.save("qwen", "fallback", "gamma")
	r.checkin("beta", `,"loaded":["qwen:latest"]`)
	r.script("gamma", status(500))
	r.script("alpha", status(500))
	r.served(r.plain("qwen"), "beta", "gamma alpha beta")
}

func TestRoutingSkipsWorkersThatCannotServe(t *testing.T) {
	r := newRoutingRig(t, 0)
	r.save("qwen", "fallback", "gamma", "beta", "alpha")
	r.checkin("gamma", `,"draining":true`)
	r.served(r.plain("qwen"), "beta", "beta")
	r.checkin("gamma", "")
	r.served(r.plain("qwen"), "gamma", "gamma")
	// Revoked: its name stays in the saved order and is passed over.
	if code, body := r.api("DELETE", "/workers/gamma", ""); code != 204 {
		t.Fatal(code, body)
	}
	r.served(r.plain("qwen"), "beta", "beta")
}

func TestRoutingRoundRobin(t *testing.T) {
	r := newRoutingRig(t, 0)
	r.save("qwen", "round_robin", "gamma", "alpha", "beta")
	for _, want := range []string{"gamma", "alpha", "beta", "gamma"} {
		r.served(r.plain("qwen"), want, want)
	}
	// Only the first changes; the rest follow in turn.
	r.script("alpha", status(500))
	r.script("beta", status(500))
	r.served(r.plain("qwen"), "gamma", "alpha beta gamma")
	r.served(r.plain("qwen"), "gamma", "beta gamma")
	r.served(r.plain("qwen"), "gamma", "gamma")
	// Another model has its own turn.
	r.save("plain", "round_robin", "gamma", "alpha", "beta")
	r.served(r.plain("plain"), "gamma", "gamma")
}

func TestRoutingStatusesThatMoveOn(t *testing.T) {
	r := newRoutingRig(t, 0)
	r.save("qwen", "fallback", "alpha", "beta")
	for _, code := range []int{401, 403, 404, 429, 500, 503} {
		r.script("alpha", status(code))
		r.served(r.plain("qwen"), "beta", "alpha beta")
	}
	r.script("alpha", status(400))
	a := r.plain("qwen")
	if got := r.called(); a.status != 400 || a.body != `{"error":{"message":"worker says 400"}}` || got != "alpha" {
		t.Errorf("400: %+v, asked %q", a, got)
	}
}

func TestRoutingStreamWithoutContentMovesOn(t *testing.T) {
	r := newRoutingRig(t, 0)
	r.save("qwen", "fallback", "alpha", "beta")
	r.script("beta", sse(false, roleChunk, textChunk, stopChunk, doneChunk))
	for name, h := range map[string]http.HandlerFunc{
		"dropped before headers":  drop,
		"dropped after role":      sse(true, roleChunk),
		"dropped after reasoning": sse(true, reasoningChunk, reasoningChunk),
		"ended after role":        sse(false, roleChunk, stopChunk, doneChunk),
		"ended after reasoning":   sse(false, reasoningChunk, stopChunk, doneChunk),
		"ended at once":           sse(false),
		"error event":             sse(false, `data: {"error":{"message":"out of memory"}}`+"\n\n"),
	} {
		t.Log(name)
		r.script("alpha", h)
		a := r.stream("qwen")
		r.served(a, "beta", "alpha beta")
		if want := roleChunk + textChunk + stopChunk + doneChunk; a.body != want {
			t.Errorf("%s: body %q", name, a.body)
		}
	}
	// A tool call is an answer, and nothing before it is lost.
	r.script("alpha", sse(false, roleChunk, reasoningChunk, toolChunk, doneChunk))
	a := r.stream("qwen")
	r.served(a, "alpha", "alpha")
	if a.body != roleChunk+reasoningChunk+toolChunk+doneChunk {
		t.Errorf("tool call: body %q", a.body)
	}
}

// opened asks for a stream in the background and reports when headers arrive.
func (r *routingRig) opened(ctx context.Context, body string) chan *http.Response {
	out := make(chan *http.Response, 1)
	go func() {
		req, _ := http.NewRequestWithContext(ctx, "POST", r.url+chatURL, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+r.client)
		if res, err := http.DefaultClient.Do(req); err == nil {
			out <- res
		}
	}()
	return out
}

func wait[T any](t *testing.T, what string, c <-chan T) (v T) {
	t.Helper()
	select {
	case v = <-c:
	case <-time.After(5 * time.Second):
		t.Fatalf("timed out waiting: %s", what)
	}
	return v
}

// paced sends first, says so, waits for next, then sends the rest.
func paced(contentType, first, rest string, sent chan<- struct{}, next <-chan struct{}) http.HandlerFunc {
	return func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Content-Type", contentType)
		io.WriteString(w, first)
		http.NewResponseController(w).Flush()
		sent <- struct{}{}
		select {
		case <-next:
			io.WriteString(w, rest)
		case <-req.Context().Done():
		}
	}
}

func TestRoutingHoldsHeadersUntilContent(t *testing.T) {
	for _, c := range []struct{ kind, body, first, rest string }{
		{"text/event-stream", `{"model":"qwen","stream":true}`, roleChunk + reasoningChunk, textChunk + doneChunk},
		{"application/json", `{"model":"qwen"}`, wholeReply[:20], wholeReply[20:]},
	} {
		r := newRoutingRig(t, time.Minute)
		r.save("qwen", "fallback", "alpha")
		sent, next := make(chan struct{}, 1), make(chan struct{})
		r.script("alpha", paced(c.kind, c.first, c.rest, sent, next))
		headers := r.opened(context.Background(), c.body)
		wait(t, "first bytes", sent)
		select {
		case <-headers:
			t.Errorf("%s: headers were sent before any content", c.kind)
			close(next)
			continue
		case <-time.After(150 * time.Millisecond):
		}
		close(next)
		res := wait(t, "headers", headers)
		b, err := io.ReadAll(res.Body)
		res.Body.Close()
		if string(b) != c.first+c.rest || err != nil || res.Header.Get("X-Hive-Worker") != "alpha" {
			t.Errorf("%s: %q %v", c.kind, b, err)
		}
	}
}

// Past the limit the worker keeps the request, and what it sent goes out at once.
func TestRoutingHoldLimitStaysWithASlowWorker(t *testing.T) {
	r := newRoutingRig(t, 100*time.Millisecond)
	r.save("qwen", "fallback", "alpha", "beta")
	sent, next := make(chan struct{}, 1), make(chan struct{})
	r.script("alpha", paced("text/event-stream", reasoningChunk, textChunk+doneChunk, sent, next))
	res := wait(t, "headers after the limit", r.opened(context.Background(), `{"model":"qwen","stream":true}`))
	defer res.Body.Close()
	head := make([]byte, len(reasoningChunk))
	if _, err := io.ReadFull(res.Body, head); err != nil || string(head) != reasoningChunk {
		t.Errorf("held part: %q %v", head, err)
	}
	close(next)
	b, err := io.ReadAll(res.Body)
	if string(b) != textChunk+doneChunk || err != nil {
		t.Errorf("rest: %q %v", b, err)
	}
	if got := r.called(); got != "alpha" {
		t.Errorf("asked %q", got)
	}
}

func TestRoutingNeverSwitchesAfterContent(t *testing.T) {
	r := newRoutingRig(t, 0)
	r.save("qwen", "fallback", "alpha", "beta")
	r.script("alpha", sse(true, roleChunk, textChunk))
	a := r.stream("qwen")
	if got := r.called(); a.status != 200 || a.body != roleChunk+textChunk || a.err == nil || got != "alpha" {
		t.Errorf("%+v, asked %q", a, got)
	}
}

func TestRoutingBrokenWholeReplyMovesOn(t *testing.T) {
	r := newRoutingRig(t, 0)
	r.save("qwen", "fallback", "alpha", "beta")
	for name, h := range map[string]http.HandlerFunc{
		"truncated": truncated,
		"empty":     jsonReply(""),
		"no answer": jsonReply(`{"choices":[{"message":{"role":"assistant","content":""}}]}`),
		"not JSON":  jsonReply("{"),
	} {
		t.Log(name)
		r.script("alpha", h)
		a := r.plain("qwen")
		r.served(a, "beta", "alpha beta")
		if a.body != wholeReply {
			t.Errorf("%s: body %q", name, a.body)
		}
	}
	r.script("alpha", jsonReply(`{"choices":[{"message":{"content":"","tool_calls":[{"id":"1"}]}}]}`))
	r.served(r.plain("qwen"), "alpha", "alpha")

	// Embeddings have no choices; being whole is enough.
	r.save("embed", "fallback", "alpha", "beta")
	r.script("alpha", truncated)
	r.script("beta", jsonReply(`{"data":[{"embedding":[1]}]}`))
	r.served(r.ask("/v1/embeddings", `{"model":"embed"}`), "beta", "alpha beta")
}

// Reaching the token limit is how a request can normally end, with or without
// text: another worker would only do the same again.
func TestRoutingTokenLimitIsACompletedReply(t *testing.T) {
	const lengthChunk = `data: {"choices":[{"delta":{"content":""},"finish_reason":"length"}]}` + "\n\n"
	r := newRoutingRig(t, 0)
	r.save("qwen", "fallback", "alpha", "beta")
	for _, chunks := range [][]string{
		{reasoningChunk, lengthChunk, usageChunk, doneChunk},
		{roleChunk, lengthChunk, doneChunk},
	} {
		r.script("alpha", sse(false, chunks...))
		a := r.ask(chatURL, `{"model":"qwen","stream":true,"stream_options":{"include_usage":true}}`)
		r.served(a, "alpha", "alpha")
		if a.body != strings.Join(chunks, "") {
			t.Errorf("stream: body %q", a.body)
		}
	}
	whole := `{"choices":[{"message":{"role":"assistant","content":"","reasoning":"hmm"},"finish_reason":"length"}]}`
	r.script("alpha", jsonReply(whole))
	a := r.plain("qwen")
	r.served(a, "alpha", "alpha")
	if a.body != whole {
		t.Errorf("whole: body %q", a.body)
	}
	// Any other empty end still moves on, and so does one with no finish at all.
	for _, reason := range []string{`"stop"`, `"content_filter"`, `null`} {
		r.script("alpha", sse(false, reasoningChunk, `data: {"choices":[{"delta":{},"finish_reason":`+reason+`}]}`+"\n\n", doneChunk))
		r.served(r.stream("qwen"), "beta", "alpha beta")
		r.script("alpha", jsonReply(`{"choices":[{"message":{"content":""},"finish_reason":`+reason+`}]}`))
		r.served(r.plain("qwen"), "beta", "alpha beta")
	}
	r.script("alpha", sse(false, reasoningChunk))
	r.served(r.stream("qwen"), "beta", "alpha beta")
}

// A healthy worker may have nothing to say. That is tried elsewhere, but when
// the last worker says the same, its reply is passed on and is no outage.
func TestRoutingLastEmptyReplyIsPassedOn(t *testing.T) {
	empty := func(finish string) string {
		return `{"choices":[{"message":{"role":"assistant","content":""},"finish_reason":` + finish + `}],"usage":{"prompt_tokens":3,"completion_tokens":1}}`
	}
	const failedChunk = `data: {"error":{"message":"out of memory"}}` + "\n\n"
	for _, workers := range [][]string{{"alpha"}, {"alpha", "beta", "gamma"}} {
		r := newRoutingRig(t, 0)
		for _, name := range r.names {
			if !slices.Contains(workers, name) {
				r.checkin(name, `,"draining":true`)
			}
		}
		r.save("qwen", "fallback", workers...)
		asked, last := strings.Join(workers, " "), workers[len(workers)-1]
		all := func(h http.HandlerFunc) {
			for _, name := range workers {
				r.script(name, h)
			}
		}
		for _, chunks := range [][]string{
			{roleChunk, stopChunk, doneChunk},
			{reasoningChunk, stopChunk, doneChunk},
			{roleChunk, stopChunk}, // ends without [DONE]
			{roleChunk, strings.Replace(stopChunk, "stop", "content_filter", 1), doneChunk},
		} {
			all(sse(false, chunks...))
			a := r.stream("qwen")
			r.served(a, last, asked)
			if a.body != strings.Join(chunks, "") {
				t.Errorf("stream: body %q", a.body)
			}
		}
		all(jsonReply(empty(`"stop"`)))
		a := r.plain("qwen")
		r.served(a, last, asked)
		if a.body != empty(`"stop"`) {
			t.Errorf("whole: body %q", a.body)
		}

		// Anything less than a normal end of the last one is still a failure,
		// whatever the workers before it said.
		all(sse(false, roleChunk, stopChunk, doneChunk))
		for name, h := range map[string]http.HandlerFunc{
			"dropped":                  sse(true, roleChunk),
			"dropped after the finish": sse(true, roleChunk, stopChunk),
			"error event":              sse(false, roleChunk, failedChunk),
			"error after the finish":   sse(false, roleChunk, stopChunk, failedChunk, doneChunk),
			"no finish reason":         sse(false, roleChunk, doneChunk),
			"whole, truncated":         truncated,
			"whole, no finish reason":  jsonReply(empty("null")),
			"whole, error":             jsonReply(`{"error":{"message":"x"},"choices":[{"message":{},"finish_reason":"stop"}]}`),
			"whole, nothing":           jsonReply(""),
		} {
			r.script(last, h)
			a := r.stream("qwen")
			if got := r.called(); a.status != 502 || a.err != nil || !strings.Contains(a.body, "every worker") || got != asked {
				t.Errorf("%s: %+v, asked %q", name, a, got)
			}
		}
	}
}

func TestRoutingStopsWhenTheClientLeaves(t *testing.T) {
	for _, c := range []struct{ kind, body, first string }{
		{"text/event-stream", `{"model":"qwen","stream":true}`, roleChunk},
		{"application/json", `{"model":"qwen"}`, wholeReply[:20]},
	} {
		r := newRoutingRig(t, time.Minute)
		r.save("qwen", "fallback", "alpha", "beta")
		sent, left := make(chan struct{}, 1), make(chan struct{})
		inner := paced(c.kind, c.first, "", sent, nil)
		r.script("alpha", func(w http.ResponseWriter, req *http.Request) { inner(w, req); close(left) })
		ctx, cancel := context.WithCancel(context.Background())
		r.opened(ctx, c.body)
		wait(t, "first bytes", sent)
		time.Sleep(50 * time.Millisecond)
		cancel()
		wait(t, "the worker to be let go", left)
		time.Sleep(100 * time.Millisecond)
		if got := r.called(); got != "alpha" {
			t.Errorf("%s: asked %q", c.kind, got)
		}
	}
}

// stalled sends first and then nothing, without ending the reply.
func stalled(code int, contentType, first string) http.HandlerFunc {
	return func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Content-Type", contentType)
		w.WriteHeader(code)
		io.WriteString(w, first)
		http.NewResponseController(w).Flush()
		<-req.Context().Done()
	}
}

// A worker that has failed is left at once, even if it keeps the connection open.
func TestRoutingLeavesAFailedWorkerThatStaysConnected(t *testing.T) {
	r := newRoutingRig(t, time.Minute)
	r.save("qwen", "fallback", "alpha", "beta")
	const errorChunk = `data: {"error":{"message":"out of memory"}}` + "\n\n"
	for name, h := range map[string]http.HandlerFunc{
		"error status": stalled(500, "application/json", "{"),
		"done":         stalled(200, "text/event-stream", roleChunk+stopChunk+doneChunk),
		"error event":  stalled(200, "text/event-stream", roleChunk+errorChunk),
	} {
		r.script("alpha", h)
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		select {
		case res := <-r.opened(ctx, `{"model":"qwen","stream":true}`):
			b, err := io.ReadAll(res.Body)
			res.Body.Close()
			if got := r.called(); string(b) != wholeReply || err != nil || got != "alpha beta" {
				t.Errorf("%s: %q %v, asked %q", name, b, err, got)
			}
		case <-ctx.Done():
			t.Errorf("%s: still waiting, asked %q", name, r.called())
		}
		cancel()
	}
	// The last worker's error is passed on only if it arrives whole.
	r = newRoutingRig(t, 100*time.Millisecond)
	r.save("qwen", "fallback", "alpha", "beta", "gamma")
	for _, name := range r.names {
		r.script(name, stalled(500, "application/json", "{"))
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	select {
	case res := <-r.opened(ctx, `{"model":"qwen"}`):
		res.Body.Close()
		if res.StatusCode != 502 {
			t.Errorf("all stalled: %d", res.StatusCode)
		}
	case <-ctx.Done():
		t.Errorf("all stalled: still waiting, asked %q", r.called())
	}
}

func TestRoutingEveryWorkerFails(t *testing.T) {
	r := newRoutingRig(t, 0)
	r.save("qwen", "fallback", "alpha", "beta", "gamma")
	r.script("alpha", drop)
	r.script("beta", sse(false, roleChunk))
	r.script("gamma", status(503))
	a := r.stream("qwen") // the last one's own error
	if got := r.called(); a.status != 503 || !strings.Contains(a.body, "worker says 503") || a.worker != "gamma" || got != "alpha beta gamma" {
		t.Errorf("%+v, asked %q", a, got)
	}
	for _, h := range []http.HandlerFunc{drop, truncated, sse(true, roleChunk), sse(false, roleChunk, doneChunk),
		func(w http.ResponseWriter, _ *http.Request) { // an error cut off half way
			w.Header().Set("Content-Length", "100")
			w.WriteHeader(500)
			io.WriteString(w, "{")
		}} {
		r.script("gamma", h)
		a = r.stream("qwen")
		if got := r.called(); a.status != 502 || a.err != nil || !strings.Contains(a.body, "every worker") || got != "alpha beta gamma" {
			t.Errorf("%+v, asked %q", a, got)
		}
	}
}

// A model with no saved setting behaves as it always did.
func TestRoutingDefaultIsUnchanged(t *testing.T) {
	r := newRoutingRig(t, 0)
	r.save("qwen", "fallback", "gamma") // someone else's setting
	r.checkin("beta", `,"loaded":["plain:latest"]`)
	r.served(r.plain("plain"), "beta", "beta") // loaded first
	r.checkin("beta", "")
	r.served(r.plain("plain"), "alpha", "alpha")

	r.script("alpha", sse(true, roleChunk))
	if a := r.stream("plain"); a.status != 200 || a.body != roleChunk || a.err == nil || r.called() != "alpha" {
		t.Errorf("dropped stream: %+v", a)
	}
	r.script("alpha", sse(false, roleChunk, doneChunk))
	if a := r.stream("plain"); a.status != 200 || a.body != roleChunk+doneChunk || r.called() != "alpha" {
		t.Errorf("empty stream: %+v", a)
	}
	r.script("alpha", truncated)
	if a := r.plain("plain"); a.status != 200 || a.err == nil || r.called() != "alpha" {
		t.Errorf("truncated reply: %+v", a)
	}
	// Headers go out with the first bytes, content or not.
	sent, next := make(chan struct{}, 1), make(chan struct{})
	r.script("alpha", paced("text/event-stream", roleChunk, doneChunk, sent, next))
	res := wait(t, "headers", r.opened(context.Background(), `{"model":"plain","stream":true}`))
	close(next)
	res.Body.Close()
	r.called()
	for _, name := range r.names {
		r.script(name, drop)
	}
	if a := r.plain("plain"); a.status != 503 || !strings.Contains(a.body, "no online worker has this model") {
		t.Errorf("all dropped: %+v", a)
	}
}

func TestRoutingUsageWithRetries(t *testing.T) {
	r := newRoutingRig(t, 0)
	r.save("qwen", "fallback", "alpha", "beta")
	r.script("alpha", sse(false, reasoningChunk, usageChunk, doneChunk)) // its counts must not be added
	r.script("beta", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		for _, c := range []string{reasoningChunk, textChunk, usageChunk, doneChunk} {
			io.WriteString(w, c)
			http.NewResponseController(w).Flush()
			if c == reasoningChunk {
				time.Sleep(150 * time.Millisecond)
			}
		}
	})
	a := r.stream("qwen")
	r.served(a, "beta", "alpha beta")
	if a.body != reasoningChunk+textChunk+doneChunk {
		t.Errorf("the extra usage event is not hidden: %q", a.body)
	}
	a = r.ask(chatURL, `{"model":"qwen","stream":true,"stream_options":{"include_usage":true}}`)
	r.served(a, "beta", "alpha beta")
	if a.body != reasoningChunk+textChunk+usageChunk+doneChunk {
		t.Errorf("asked for usage: %q", a.body)
	}
	// The time a failed worker took is not part of the speed.
	r.script("alpha", func(w http.ResponseWriter, _ *http.Request) { time.Sleep(200 * time.Millisecond); status(500)(w, nil) })
	r.script("beta", whole)
	r.served(r.plain("qwen"), "beta", "alpha beta")
	r.script("beta", drop)
	r.script("gamma", drop)
	r.plain("qwen")

	_, body := r.api("GET", "/usage", "")
	var u entity.Usage
	if err := json.Unmarshal([]byte(body), &u); err != nil || len(u.Recent) != 4 {
		t.Fatal(err, body)
	}
	for i, want := range []entity.Request{
		{Model: "qwen", Status: 502},
		{Model: "qwen", Worker: "beta", Status: 200, PromptTokens: 3, CompletionTokens: 5},
		{Model: "qwen", Worker: "beta", Status: 200, PromptTokens: 7, CompletionTokens: 11},
		{Model: "qwen", Worker: "beta", Status: 200, PromptTokens: 7, CompletionTokens: 11},
	} {
		q := u.Recent[i]
		if q.Model != want.Model || q.Worker != want.Worker || q.Status != want.Status ||
			q.PromptTokens != want.PromptTokens || q.CompletionTokens != want.CompletionTokens {
			t.Errorf("request %d: %+v, want %+v", i, q, want)
		}
	}
	if q := u.Recent[1]; q.GenerateMS >= 150 || q.DurationMS < 200 {
		t.Errorf("whole reply timed %d of %d ms", q.GenerateMS, q.DurationMS)
	}
	if q := u.Recent[3]; q.GenerateMS < 140 {
		t.Errorf("the held part is missing from the time: %d ms", q.GenerateMS)
	}
}

func TestRoutingInFlightCounts(t *testing.T) {
	r := newRoutingRig(t, time.Minute)
	r.save("qwen", "fallback", "alpha", "beta")
	hold := func(name string) (release func()) {
		sent, next := make(chan struct{}, 1), make(chan struct{})
		r.script(name, paced("text/event-stream", roleChunk, textChunk+doneChunk, sent, next))
		headers := r.opened(context.Background(), `{"model":"qwen","stream":true}`)
		wait(t, "first bytes", sent)
		r.script(name, whole)
		return func() {
			close(next)
			res := wait(t, "headers", headers)
			io.Copy(io.Discard, res.Body)
			res.Body.Close()
			time.Sleep(50 * time.Millisecond)
			r.called()
		}
	}
	// "plain" has no setting, so it goes to the least busy worker, then by name.
	release := hold("alpha")
	r.called()
	r.served(r.plain("plain"), "beta", "beta")
	release()
	r.served(r.plain("plain"), "alpha", "alpha")

	for _, h := range []http.HandlerFunc{drop, status(500), truncated, sse(false, roleChunk), sse(true, roleChunk)} {
		for _, name := range r.names {
			r.script(name, h)
		}
		r.stream("qwen")
	}
	for _, name := range r.names {
		r.script(name, whole)
	}
	r.called()
	r.served(r.plain("plain"), "alpha", "alpha") // nothing left counted on alpha
	release = hold("alpha")
	r.called()
	r.served(r.plain("plain"), "beta", "beta") // nor on beta
	release()
}

func TestRoutingInsideACombo(t *testing.T) {
	r := newRoutingRig(t, 0)
	if code, body := r.api("PUT", "/adapters", `{"combos":[{"name":"both","models":["qwen","plain"],"strategy":"fallback"}]}`); code != 204 {
		t.Fatal(code, body)
	}
	r.save("qwen", "fallback", "gamma", "beta", "alpha")
	r.served(r.plain("both"), "gamma", "gamma")
	n := 0
	for _, name := range r.names {
		r.script(name, func(w http.ResponseWriter, req *http.Request) {
			r.mu.Lock()
			n++
			failing := n <= 3
			r.mu.Unlock()
			if failing {
				drop(w, req)
			}
			whole(w, req)
		})
	}
	r.served(r.plain("both"), "alpha", "gamma beta alpha alpha")
}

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

func captureLog(t *testing.T) *syncBuffer {
	out, old, w, flags := &syncBuffer{}, slog.Default(), log.Writer(), log.Flags()
	slog.SetDefault(slog.New(slog.NewTextHandler(out, nil)))
	t.Cleanup(func() { slog.SetDefault(old); log.SetOutput(w); log.SetFlags(flags) })
	return out
}

func (r *routingRig) overview() (o entity.Overview) {
	r.t.Helper()
	_, body := r.api("GET", "/overview", "")
	if err := json.Unmarshal([]byte(body), &o); err != nil {
		r.t.Fatal(err, body)
	}
	return o
}

func (r *routingRig) routingOf(model string) *entity.Routing {
	r.t.Helper()
	for _, m := range r.overview().Models {
		if m.Name == model {
			return m.Routing
		}
	}
	return nil
}

func TestRoutingSurvivesRestartAndHiveYAML(t *testing.T) {
	r := newRoutingRig(t, 0)
	r.save("qwen", "round_robin", "gamma", "beta", "alpha")
	check := func(when string) {
		t.Helper()
		if s := r.routingOf("qwen"); s == nil || s.Mode != "round_robin" || !slices.Equal(s.Workers, []string{"gamma", "beta", "alpha"}) {
			t.Errorf("%s: %+v", when, s)
		}
	}
	check("saved")
	if st, err := os.Stat(filepath.Join(r.dir, "routing.json")); err != nil || st.Mode().Perm() != 0o600 {
		t.Errorf("file: %v %v", st, err)
	}
	r.start()
	check("after a restart")
	r.served(r.plain("qwen"), "gamma", "gamma")

	// The model list is replaced, without the model and then with it again.
	rewrite(t, filepath.Join(r.dir, "hive.yaml"), "models:\n  plain: { type: chat, workers: [alpha] }\n")
	if o := r.overview(); len(o.Models) != 1 {
		t.Fatalf("models: %+v", o.Models)
	}
	rewrite(t, filepath.Join(r.dir, "hive.yaml"), routingModels+"  new: { type: chat, workers: [alpha] }\n")
	check("after hive.yaml changed")
	r.served(r.plain("qwen"), "beta", "beta")
}

// hive.yaml may hold names that the dashboard would refuse. Whatever can be
// listed can have a setting, and no save makes the file unreadable.
func TestRoutingOfAnyListedName(t *testing.T) {
	for _, name := range []string{"_foo", "my model", `a"b<c>é`, "", strings.Repeat("a", 195)} {
		r := newRoutingRig(t, 0)
		listed, _ := json.Marshal(name)
		rewrite(t, filepath.Join(r.dir, "hive.yaml"), routingModels+"  "+string(listed)+": { type: chat, workers: [alpha] }\n")
		r.save("qwen", "fallback", "gamma")
		r.save(name, "round_robin", "alpha")
		if r.overview().RoutingDamaged {
			t.Fatalf("%q: the hub cannot read its own file", name)
		}
		if s := r.routingOf(name); s == nil || s.Mode != "round_robin" {
			t.Errorf("%q: %+v", name, s)
		}
		r.served(r.plain("qwen"), "gamma", "gamma")
		if code, body := r.api("DELETE", "/models/routing?name="+url.QueryEscape(name), ""); code != 204 || r.routingOf(name) != nil {
			t.Errorf("%q: clear %d %s", name, code, body)
		}
	}
}

func TestRoutingNeverWritesWhatItCannotRead(t *testing.T) {
	path := filepath.Join(t.TempDir(), "routing.json")
	repo := file_repository.NewRoutingRepository(path)
	set := func(name string, s entity.Routing) error {
		return repo.Update(func(m map[string]entity.Routing) error { m[name] = s; return nil })
	}
	if err := set("a:latest", entity.Routing{Mode: "fallback"}); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(path)
	for name, s := range map[string]entity.Routing{"b": {Mode: "random"}, "a": {Mode: "fallback"}, "c": {Mode: "fallback", Workers: []string{"x", "x"}}} {
		if set(name, s) == nil {
			t.Errorf("wrote %q %+v", name, s)
		}
	}
	if after, _ := os.ReadFile(path); !bytes.Equal(before, after) {
		t.Errorf("file changed: %s", after)
	}
}

// The other tests build a hub of their own; this is the one that ships.
func TestRealHubKeepsAndShowsRouting(t *testing.T) {
	dir := t.TempDir()
	rewrite(t, filepath.Join(dir, "hive.yaml"), config)
	keysPath := filepath.Join(dir, "data", "keys.json")
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	l.Close()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- RunHub(ctx, HubOptions{ConfigPath: filepath.Join(dir, "hive.yaml"), KeysPath: keysPath, Listen: addr, InContainer: true})
	}()
	defer func() { cancel(); <-done }()
	up := false
	for range 200 {
		if c, err := net.Dial("tcp", addr); err == nil {
			c.Close()
			up = true
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !up {
		t.Fatal("the hub did not start")
	}
	admin, _ := NewAdmin(keysPath).AdminKey()
	api := "http://" + addr + "/hive/api/v1"
	if code, body, _ := do(t, "PUT", api+"/models/routing", admin, `{"name":"qwen","mode":"round_robin"}`); code != 204 {
		t.Errorf("save: %d %s", code, body)
	}
	if _, body, _ := do(t, "GET", api+"/overview", admin, ""); !strings.Contains(body, `"routing":{"mode":"round_robin","workers":[]}`) {
		t.Errorf("overview: %s", body)
	}
	if _, err := os.Stat(filepath.Join(dir, "data", "routing.json")); err != nil {
		t.Error(err)
	}
}

func TestRoutingMissingFile(t *testing.T) {
	out := captureLog(t)
	r := newRoutingRig(t, 0)
	if o := r.overview(); o.RoutingDamaged || r.routingOf("qwen") != nil {
		t.Errorf("settings out of nowhere: %+v", o)
	}
	r.served(r.plain("qwen"), "alpha", "alpha")
	if strings.Contains(out.String(), "routing") {
		t.Errorf("logged: %s", out)
	}
	if _, err := os.Stat(filepath.Join(r.dir, "routing.json")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the file was created: %v", err)
	}
}

func TestRoutingDamagedFile(t *testing.T) {
	good := `"plain":{"mode":"fallback","workers":["gamma"]}`
	for _, damaged := range []string{
		"", "{", "null", "{}", `{"models":{` + good, `{"models":{` + good + `}} x`,
		`{"models":{` + good + `,"qwen":{"mode":"random","workers":[]}}}`,
		`{"models":{` + good + `,"qwen":{"mode":"fallback","workers":["beta","beta"]}}}`,
		`{"models":{` + good + `,"plain:latest":{"mode":"fallback","workers":["beta"]}}}`,
	} {
		t.Run(damaged, func(t *testing.T) {
			out := captureLog(t)
			r := newRoutingRig(t, 0)
			path := filepath.Join(r.dir, "routing.json")
			if err := os.WriteFile(path, []byte(damaged), 0o600); err != nil {
				t.Fatal(err)
			}
			r.start()
			if !strings.Contains(out.String(), "routing settings not read") {
				t.Errorf("not logged at start: %s", out)
			}
			r.served(r.plain("plain"), "alpha", "alpha")
			r.script("alpha", sse(false, roleChunk, doneChunk)) // the default hands this on as it is
			r.served(r.stream("plain"), "alpha", "alpha")
			if !r.overview().RoutingDamaged || r.routingOf("plain") != nil {
				t.Error("the overview does not say so")
			}
			if n := strings.Count(out.String(), "routing settings not read"); n != 1 {
				t.Errorf("logged %d times", n)
			}
			for _, c := range [][3]string{{"PUT", "/models/routing", `{"name":"qwen","mode":"fallback","workers":["beta"]}`},
				{"DELETE", "/models/routing?name=qwen", ""}} {
				if code, body := r.api(c[0], c[1], c[2]); code != 409 || !strings.Contains(body, `"code":"routing_damaged"`) {
					t.Errorf("%s: %d %s", c[0], code, body)
				}
			}
			if b, _ := os.ReadFile(path); string(b) != damaged {
				t.Errorf("overwritten with %q", b)
			}
			// Repaired by hand: used at once.
			if err := os.WriteFile(path, []byte(`{"models":{`+good+`}}`), 0o600); err != nil {
				t.Fatal(err)
			}
			r.served(r.plain("plain"), "gamma", "gamma")
		})
	}
}

func TestRoutingAPI(t *testing.T) {
	r := newAdminRig(t)
	const path, good = "/models/routing", `{"name":"qwen","mode":"round_robin","workers":["alpha"]}`
	for _, c := range [][2]string{{"PUT", path}, {"DELETE", path + "?name=qwen"}} {
		r.want(403, "read_only_key", c[0], c[1], r.viewer, "", good)
		for _, key := range []string{"", r.client, r.alpha} {
			r.clock = r.clock.Add(time.Minute) // stay clear of the rate limit
			r.want(401, "unauthorized", c[0], c[1], key, "", good)
		}
		_, cookie := login(t, r.url, r.admin)
		if code, _, _ := browser(t, r.url, c[0], c[1], cookie, good, false); code != 401 {
			t.Errorf("%s by cookie without the header: %d", c[0], code)
		}
		if code, body, _ := browser(t, r.url, c[0], c[1], cookie, good, true); code != 204 {
			t.Errorf("%s by cookie: %d %s", c[0], code, body)
		}
	}
	for _, bad := range []string{`{"name":"qwen","workers":["alpha"]}`, `{"name":"qwen","mode":"random","workers":[]}`,
		`{"name":"qwen","mode":"fallback","workers":["alpha","alpha"]}`, `{"name":"qwen","mode":"fallback","x":1}`, `[]`, ``} {
		r.want(400, "invalid_routing", "PUT", path, r.admin, "", bad)
	}
	r.want(404, "unknown_model", "PUT", path, r.admin, "", `{"name":"nobody","mode":"fallback"}`)
	r.want(404, "unknown_worker", "PUT", path, r.admin, "", `{"name":"qwen","mode":"fallback","workers":["nobody"]}`)
	r.want(404, "unknown_model", "DELETE", path+"?name=nobody", r.admin, "", "")

	overview := func() string { return r.want(200, "", "GET", "/overview", r.viewer, "", "") }
	if body := overview(); strings.Contains(body, `"routing":{`) || !strings.Contains(body, `"routing":null`) {
		t.Errorf("a refused change was saved: %s", body)
	}
	rev := r.overview().Revision
	r.want(204, "", "PUT", path, r.admin, "", `{"name":"qwen:latest","mode":"fallback"}`)
	if body := overview(); !strings.Contains(body, `"routing":{"mode":"fallback","workers":[]}`) {
		t.Errorf("overview: %s", body)
	}
	r.want(204, "", "PUT", path, r.admin, "", good)
	if body := overview(); !strings.Contains(body, `"routing":{"mode":"round_robin","workers":["alpha"]}`) {
		t.Errorf("overview: %s", body)
	}
	if r.overview().Revision != rev {
		t.Error("routing changed the revision of the model list")
	}
	r.want(204, "", "DELETE", path+"?name=qwen", r.admin, "", "")
	if body := overview(); strings.Contains(body, `"routing":{`) {
		t.Errorf("not cleared: %s", body)
	}
	r.want(204, "", "DELETE", path+"?name=qwen", r.admin, "", "") // already the default

	// A setting can be cleared after its model has left the list.
	r.want(204, "", "PUT", path, r.admin, "", good)
	r.want(204, "", "DELETE", "/models?name=qwen", r.admin, rev, "")
	r.want(204, "", "DELETE", path+"?name=qwen", r.admin, "", "")
	r.want(404, "unknown_model", "DELETE", path+"?name=qwen", r.admin, "", "")
}
