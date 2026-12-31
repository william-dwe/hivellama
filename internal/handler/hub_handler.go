package handler

import (
	"encoding/json"
	"net/http"
	"path/filepath"

	"github.com/william-dwe/hivellama/internal/entity"
	"github.com/william-dwe/hivellama/internal/errorlist"
	"github.com/william-dwe/hivellama/internal/usecase"
)

type HubHandler struct {
	hub  usecase.HubUsecase
	dist string // ready-built worker programs
}

func NewHubHandler(u usecase.HubUsecase, dist string) *HubHandler {
	return &HubHandler{hub: u, dist: dist}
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
	if err := h.hub.AuthClient(bearer(r)); err != nil {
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
	worker, res, done, err := h.hub.Route(r.Context(), r.URL.Path, req.Model, body)
	if err != nil {
		writeError(w, err)
		return
	}
	defer done()
	w.Header().Set("X-Hive-Worker", worker)
	relay(w, res)
}

func (h *HubHandler) Models(w http.ResponseWriter, r *http.Request) {
	if err := h.hub.AuthClient(bearer(r)); err != nil {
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
