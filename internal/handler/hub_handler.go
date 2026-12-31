package handler

import (
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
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
