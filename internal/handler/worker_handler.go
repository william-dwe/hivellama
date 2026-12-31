package handler

import (
	"encoding/json"
	"net/http"

	"github.com/william-dwe/hivellama/internal/errorlist"
	"github.com/william-dwe/hivellama/internal/usecase"
)

type WorkerHandler struct{ worker usecase.WorkerUsecase }

func NewWorkerHandler(u usecase.WorkerUsecase) *WorkerHandler { return &WorkerHandler{worker: u} }

func (h *WorkerHandler) Inference(w http.ResponseWriter, r *http.Request) {
	if err := h.worker.Auth(bearer(r)); err != nil {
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
	res, done, err := h.worker.Forward(r.Context(), r.URL.Path, req.Model, body)
	if err != nil {
		writeError(w, err)
		return
	}
	defer done()
	relay(w, res)
}

// Show describes one downloaded model to the hub.
func (h *WorkerHandler) Show(w http.ResponseWriter, r *http.Request) {
	if err := h.worker.Auth(bearer(r)); err != nil {
		writeError(w, err)
		return
	}
	var req struct {
		Model string `json:"model"`
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req) != nil || req.Model == "" {
		writeError(w, errorlist.ErrUnknownModel)
		return
	}
	d, err := h.worker.Show(r.Context(), req.Model)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, d)
}
