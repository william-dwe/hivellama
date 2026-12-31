package usecase

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/william-dwe/hivellama/internal/entity"
	"github.com/william-dwe/hivellama/internal/errorlist"
	"github.com/william-dwe/hivellama/internal/repository"
)

// holdLimit is how long a stream may go without content, from its headers on,
// before the hub stays with its worker and passes on what there is. Loading a
// model does not count: Ollama sends headers with its first token. So this is
// time to reason in. A longer limit protects more replies, but hides the
// reasoning for longer, and clients give up when no headers come (9router after
// 60 seconds, loading included).
const holdLimit = 20 * time.Second

// SaveRouting sets how requests for a model are spread over its workers.
func (u *DashboardUsecaseImpl) SaveRouting(model string, s entity.Routing, source string) error {
	if u.RoutingRepo == nil || !s.Valid() {
		return errorlist.ErrInvalidRouting
	}
	if !slices.ContainsFunc(u.Config.Models(), named(model)) {
		return errorlist.ErrUnknownModel
	}
	keys, err := u.Keys.Load()
	if err != nil {
		return err
	}
	for _, w := range s.Workers {
		if keys.Workers[w] == "" {
			return fmt.Errorf("%w: %q", errorlist.ErrUnknownWorker, w)
		}
	}
	if s.Workers == nil {
		s.Workers = []string{}
	}
	err = u.updateRouting(func(models map[string]entity.Routing) error {
		models[entity.CanonicalName(model)] = s
		return nil
	})
	if err == nil {
		slog.Info("routing saved", "model", model, "mode", s.Mode, "workers", s.Workers, "from", source)
	}
	return err
}

// ClearRouting returns a model to the default. The model may have left the list.
func (u *DashboardUsecaseImpl) ClearRouting(model, source string) error {
	if u.RoutingRepo == nil {
		return errorlist.ErrInvalidRouting
	}
	known := slices.ContainsFunc(u.Config.Models(), named(model))
	err := u.updateRouting(func(models map[string]entity.Routing) error {
		name := entity.CanonicalName(model)
		if _, set := models[name]; !set && !known {
			return errorlist.ErrUnknownModel
		}
		delete(models, name)
		return nil
	})
	if err == nil {
		slog.Info("routing cleared", "model", model, "from", source)
	}
	return err
}

func (u *DashboardUsecaseImpl) updateRouting(change func(map[string]entity.Routing) error) error {
	err := u.RoutingRepo.Update(change)
	if errors.Is(err, errorlist.ErrRoutingDamaged) {
		return errorlist.ErrRoutingDamaged // the details are in the log
	}
	return err
}

// routing returns the saved settings by canonical model name. A damaged file
// means none, and is logged once until that changes.
func (u *HubUsecaseImpl) routing() (models map[string]entity.Routing, damaged bool) {
	if u.Routing == nil {
		return nil, false
	}
	models, err := u.Routing.Load()
	msg := ""
	if err != nil {
		msg = err.Error()
	}
	u.mu.Lock()
	news := msg != "" && msg != u.routingError
	u.routingError = msg
	u.mu.Unlock()
	if news {
		slog.Error("routing settings not read, every model uses the default", "error", err)
	}
	return models, err != nil
}

// arrange puts candidates in the order s asks for.
func (u *HubUsecaseImpl) arrange(model string, s entity.Routing, candidates []entity.Worker) []entity.Worker {
	place := func(w entity.Worker) int {
		if i := slices.Index(s.Workers, w.Name); i >= 0 {
			return i
		}
		return len(s.Workers)
	}
	slices.SortFunc(candidates, func(a, b entity.Worker) int {
		if d := place(a) - place(b); d != 0 {
			return d
		}
		return strings.Compare(a.Name, b.Name)
	})
	if s.Mode != entity.StrategyRoundRobin || len(candidates) < 2 {
		return candidates
	}
	name := entity.CanonicalName(model)
	u.mu.Lock()
	turn := u.workerTurns[name] % len(candidates)
	u.workerTurns[name]++
	u.mu.Unlock()
	return slices.Concat(candidates[turn:], candidates[:turn])
}

// sendInOrder tries workers in turn until one has an answer to pass on. Until
// then nothing has reached the client, so the next worker can start afresh.
func (u *HubUsecaseImpl) sendInOrder(ctx context.Context, path, model string, keys repository.Keys, workers []entity.Worker, body []byte) (Routed, error) {
	if len(workers) == 0 {
		return Routed{}, errorlist.ErrNoWorker
	}
	for i, w := range workers {
		u.add(w.Name, 1)
		res, since, err := u.try(ctx, path, w, keys.Workers[w.Name], body, i == len(workers)-1)
		if err == nil {
			return Routed{Model: model, Worker: w.Name, Response: res, Since: since,
				Done: func() { res.Body.Close(); u.add(w.Name, -1) }}, nil
		}
		u.add(w.Name, -1)
		if ctx.Err() != nil { // the client left
			return Routed{}, ctx.Err()
		}
		slog.Warn("worker gave no answer", "worker", w.Name, "model", model, "error", err)
	}
	return Routed{}, errorlist.ErrWorkersFailed
}

// try asks one worker and returns its reply once it is fit to pass on. From the
// last worker that includes an error, or a normal end with no content; since is when the reply began to be made.
func (u *HubUsecaseImpl) try(ctx context.Context, path string, w entity.Worker, key string, body []byte, last bool) (_ *http.Response, since time.Time, err error) {
	since = time.Now()
	res, err := u.Upstream.Send(ctx, "http://"+w.Address, path, key, body)
	if err != nil {
		return nil, since, err
	}
	upstream := res.Body
	defer func() {
		if err != nil {
			upstream.Close()
		}
	}()
	limit := u.Hold
	if limit == 0 {
		limit = holdLimit
	}
	if retryable(res.StatusCode) {
		if !last {
			return nil, since, fmt.Errorf("status %d", res.StatusCode)
		}
		// Worth passing on, but not worth waiting for without end.
		defer time.AfterFunc(limit, func() { upstream.Close() }).Stop()
	}
	ok := res.StatusCode >= 200 && res.StatusCode < 300
	if ok && strings.HasPrefix(res.Header.Get("Content-Type"), "text/event-stream") {
		s := newHeldStream(upstream)
		since, err = s.hold(path, limit)
		if err != nil && !(last && err == errEmptyAnswer) {
			s.Close()
			return nil, since, err
		}
		res.Body = s
		return res, since, nil
	}
	b, err := io.ReadAll(upstream)
	if err != nil {
		return nil, since, err
	}
	if ok {
		answered, finished := inspect(path, b)
		if !answered && !(last && finished && !reportsError(b)) {
			return nil, since, errNoContent
		}
	}
	upstream.Close()
	res.Body = io.NopCloser(bytes.NewReader(b))
	return res, since, nil
}

var (
	errNoContent = errors.New("the reply has no content")
	// errEmptyAnswer is a stream that ended normally with nothing in it: another
	// worker may do better, but from the last one it is the answer.
	errEmptyAnswer = errors.New("the reply ended normally but has no content")
)

// inspect reads a whole reply or one event of a stream. answered means that it
// carries something for the client, finished that it says why it ended. For chat
// an answer is text, a tool call, or word that the token limit was reached: such
// a reply is complete, however little it says.
func inspect(path string, b []byte) (answered, finished bool) {
	if path != chatPath {
		return json.Valid(b), false
	}
	type message struct {
		Content   json.RawMessage `json:"content"`
		ToolCalls json.RawMessage `json:"tool_calls"`
	}
	var reply struct {
		Choices []struct {
			Message message `json:"message"`
			Delta   message `json:"delta"`
			Finish  string  `json:"finish_reason"`
		} `json:"choices"`
	}
	if json.Unmarshal(b, &reply) != nil {
		return false, false
	}
	filled := func(v json.RawMessage) bool {
		s := string(v)
		return s != "" && s != "null" && s != `""` && s != "[]"
	}
	for _, c := range reply.Choices {
		if c.Finish == "length" || filled(c.Message.Content) || filled(c.Message.ToolCalls) || filled(c.Delta.Content) || filled(c.Delta.ToolCalls) {
			answered = true
		}
		finished = finished || c.Finish != ""
	}
	return answered, finished
}

func reportsError(event []byte) bool {
	var e struct {
		Error any `json:"error"`
	}
	return json.Unmarshal(event, &e) == nil && e.Error != nil
}

type streamLine struct {
	b   []byte
	err error
}

// heldStream is a stream whose start was read to look for content. Reading it
// gives that start again, then the rest as it arrives.
type heldStream struct {
	body  io.ReadCloser
	lines chan streamLine
	done  chan struct{}
	close sync.Once
	ready bytes.Buffer
	err   error
}

func newHeldStream(body io.ReadCloser) *heldStream {
	s := &heldStream{body: body, lines: make(chan streamLine), done: make(chan struct{})}
	// Lines are read apart from the reader, so that hold can stop waiting for
	// one without losing it.
	go func() {
		r := bufio.NewReaderSize(body, 32<<10)
		for {
			b, err := r.ReadBytes('\n')
			select {
			case s.lines <- streamLine{b, err}:
			case <-s.done:
				return
			}
			if err != nil {
				return
			}
		}
	}()
	return s
}

// hold returns once there is content or limit has passed, or an error when the
// stream ended or reported an error first. first is when its first event came.
func (s *heldStream) hold(path string, limit time.Duration) (first time.Time, err error) {
	timer := time.NewTimer(limit)
	defer timer.Stop()
	finished := false
	empty := func() error {
		if finished {
			return errEmptyAnswer
		}
		return errNoContent
	}
	for {
		select {
		case <-timer.C:
			return first, nil
		case l := <-s.lines:
			s.ready.Write(l.b)
			s.err = l.err
			if data, ok := bytes.CutPrefix(l.b, []byte("data:")); ok {
				data = bytes.TrimSpace(data)
				if bytes.Equal(data, []byte("[DONE]")) {
					return first, empty()
				}
				if first.IsZero() {
					first = time.Now()
				}
				answered, ended := inspect(path, data)
				if answered {
					return first, nil
				}
				finished = finished || ended
				if reportsError(data) {
					return first, errors.New("the stream reported an error")
				}
			}
			if l.err == io.EOF {
				return first, empty()
			}
			if l.err != nil {
				return first, l.err
			}
		}
	}
}

func (s *heldStream) Read(p []byte) (int, error) {
	for s.ready.Len() == 0 {
		if s.err != nil {
			return 0, s.err
		}
		select {
		case l := <-s.lines:
			s.ready.Write(l.b)
			s.err = l.err
		case <-s.done:
			return 0, http.ErrBodyReadAfterClose
		}
	}
	return s.ready.Read(p)
}

func (s *heldStream) Close() error {
	s.close.Do(func() { close(s.done) })
	return s.body.Close()
}
