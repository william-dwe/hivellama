package handler

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/william-dwe/hivellama/internal/entity"
)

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
	first, last        time.Time // of a streamed reply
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
	if m.streamed {
		q.GenerateMS = m.last.Sub(m.first).Milliseconds()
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
