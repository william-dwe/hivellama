package handler

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"github.com/william-dwe/hivellama/internal/entity"
	"github.com/william-dwe/hivellama/internal/errorlist"
	"github.com/william-dwe/hivellama/internal/usecase"
)

type HubHandler struct {
	hub   usecase.HubUsecase
	usage usecase.UsageUsecase
	dist  string // ready-built worker programs
}

func NewHubHandler(u usecase.HubUsecase, usage usecase.UsageUsecase, dist string) *HubHandler {
	return &HubHandler{hub: u, usage: usage, dist: dist}
}

// Download hands the worker program to a device that knows its worker key.
func (h *HubHandler) Download(w http.ResponseWriter, r *http.Request) {
	// Said before the key is checked: ./hive asks before it joins over https,
	// because the program of an older hub would then refuse that URL.
	w.Header().Set("X-Hive-Worker-Https", "1")
	name, key, _ := r.BasicAuth()
	if err := h.hub.AuthWorker(name, key); err != nil {
		w.Header().Set("WWW-Authenticate", `Basic realm="hivellama"`)
		writeError(w, err)
		return
	}
	platform := r.PathValue("platform")
	if platform != "darwin-arm64" {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	http.ServeFile(w, r, filepath.Join(h.dist, "hive-"+platform))
}

func (h *HubHandler) Inference(w http.ResponseWriter, r *http.Request) {
	key, err := h.hub.AuthClient(bearer(r))
	if err != nil {
		writeError(w, err)
		return
	}
	body, err := readBody(w, r)
	if err != nil {
		writeError(w, err)
		return
	}
	var req struct {
		Model string `json:"model"`
	}
	if json.Unmarshal(body, &req) != nil || req.Model == "" {
		writeError(w, errorlist.ErrUnknownModel)
		return
	}
	// Token counts of a streamed reply come in an extra event, asked for here
	// and kept from a client that did not ask.
	hide := false
	if h.usage.CountStreams() {
		body, hide = askForUsage(r.URL.Path, body)
	}
	started := time.Now()
	q := entity.Request{Model: req.Model, Key: key, Status: http.StatusBadGateway}
	m := &meter{}
	// Deferred, so that a reply cut off half way is counted too.
	defer func() {
		q.DurationMS = time.Since(started).Milliseconds()
		m.fill(&q, started)
		h.usage.Record(q)
	}()
	routed, err := h.hub.Route(r.Context(), r.URL.Path, req.Model, body)
	if err != nil {
		q.Status = writeError(w, err)
		if errors.Is(err, errorlist.ErrUnknownModel) {
			q.Model = "(unknown)" // don't let made-up names fill the history
		}
		return
	}
	defer routed.Done()
	m.first = routed.Since
	q.Model, q.Worker, q.Status = routed.Model, routed.Worker, routed.Response.StatusCode
	w.Header().Set("X-Hive-Worker", routed.Worker)
	w.Header().Set("X-Hive-Model", routed.Model)
	relay(w, m.watch(routed.Response, hide))
}

func (h *HubHandler) Models(w http.ResponseWriter, r *http.Request) {
	if _, err := h.hub.AuthClient(bearer(r)); err != nil {
		writeError(w, err)
		return
	}
	data := []map[string]any{}
	for _, m := range h.hub.Models() {
		data = append(data, map[string]any{"id": m.Name, "object": "model", "owned_by": "hivellama", "type": m.Type})
	}
	writeJSON(w, http.StatusOK, map[string]any{"object": "list", "data": data})
}

func (h *HubHandler) Checkin(w http.ResponseWriter, r *http.Request) {
	var rep entity.Report
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&rep); err != nil {
		writeError(w, errorlist.ErrBadReport)
		return
	}
	reply, err := h.hub.Checkin(bearer(r), rep)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, reply)
}

// askForUsage adds stream_options.include_usage to a streamed chat request that
// says nothing about it; hide reports that it did.
func askForUsage(path string, body []byte) (out []byte, hide bool) {
	if path != "/v1/chat/completions" {
		return body, false
	}
	var req map[string]json.RawMessage
	if json.Unmarshal(body, &req) != nil || string(req["stream"]) != "true" || req["stream_options"] != nil {
		return body, false
	}
	req["stream_options"] = json.RawMessage(`{"include_usage":true}`)
	out, err := json.Marshal(req)
	if err != nil {
		return body, false
	}
	return out, true
}

// The most of a reply that is not streamed that is kept to read its counts.
const maxMetered = 8 << 20

// meter reads the token counts off a reply as it passes through.
type meter struct {
	prompt, completion int
	first, last        time.Time // of a streamed reply; first is preset by Routed.Since
	whole              bytes.Buffer
	streamed           bool
}

type usageEvent struct {
	Choices []json.RawMessage `json:"choices"`
	Usage   *struct {
		Prompt     int `json:"prompt_tokens"`
		Completion int `json:"completion_tokens"`
	} `json:"usage"`
}

func (m *meter) read(b []byte) (usageOnly bool) {
	var e usageEvent
	if json.Unmarshal(b, &e) != nil || e.Usage == nil {
		return false
	}
	m.prompt, m.completion = e.Usage.Prompt, e.Usage.Completion
	return len(e.Choices) == 0
}

// watch returns res with a body that is counted as it is read.
func (m *meter) watch(res *http.Response, hide bool) *http.Response {
	out := *res
	if strings.HasPrefix(res.Header.Get("Content-Type"), "text/event-stream") {
		m.streamed = true
		out.Body = io.NopCloser(&events{m: m, hide: hide, r: bufio.NewReaderSize(res.Body, 32<<10)})
		return &out
	}
	out.Body = io.NopCloser(io.TeeReader(res.Body, limited{&m.whole}))
	return &out
}

func (m *meter) fill(q *entity.Request, started time.Time) {
	if !m.first.IsZero() {
		started = m.first
	}
	if m.streamed {
		q.GenerateMS = max(0, m.last.Sub(m.first).Milliseconds())
	} else {
		m.read(m.whole.Bytes())
		q.GenerateMS = time.Since(started).Milliseconds()
	}
	q.PromptTokens, q.CompletionTokens = m.prompt, m.completion
}

type limited struct{ b *bytes.Buffer }

func (l limited) Write(p []byte) (int, error) {
	if l.b.Len()+len(p) <= maxMetered {
		l.b.Write(p)
	}
	return len(p), nil
}

// events passes a stream on one line at a time, so tokens are not held back.
type events struct {
	m       *meter
	r       *bufio.Reader
	hide    bool
	pending []byte
	skip    bool // the blank line that ends a hidden event
	err     error
}

func (e *events) Read(p []byte) (int, error) {
	for len(e.pending) == 0 {
		if e.err != nil {
			return 0, e.err
		}
		var line []byte
		line, e.err = e.r.ReadBytes('\n')
		if e.skip && len(bytes.TrimSpace(line)) == 0 && len(line) > 0 {
			e.skip = false
			continue
		}
		data, ok := bytes.CutPrefix(line, []byte("data:"))
		if ok && !bytes.Equal(bytes.TrimSpace(data), []byte("[DONE]")) {
			now := time.Now()
			if e.m.first.IsZero() {
				e.m.first = now
			}
			e.m.last = now
			if e.m.read(bytes.TrimSpace(data)) && e.hide {
				e.skip = true
				continue
			}
		}
		e.pending = line
	}
	n := copy(p, e.pending)
	e.pending = e.pending[n:]
	return n, nil
}
