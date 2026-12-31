package handler

import (
	"encoding/json"
	"fmt"
	"html/template"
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

var statusPage = template.Must(template.New("status").Funcs(template.FuncMap{
	"gb": func(b uint64) string { return fmt.Sprintf("%.1f GB", float64(b)/1e9) },
}).Parse(`<!doctype html><meta charset="utf-8"><meta http-equiv="refresh" content="10"><title>Hivellama</title>
<style>body{font:14px system-ui;margin:2rem}td,th{border:1px solid #ccc;padding:4px 8px;text-align:left}table{border-collapse:collapse}</style>
<h1>Hivellama</h1>
{{range .Warnings}}<p>⚠ {{.}}</p>{{end}}
<h2>Workers</h2><table><tr><th>Name<th>State<th>Memory<th>Free disk<th>Installed<th>Loaded<th>Downloading</tr>
{{range .Workers}}<tr><td>{{.Name}}<td>{{if .Online $.Now}}online{{else}}offline{{end}}<td>{{gb .RAMBytes}}<td>{{gb .FreeDiskBytes}}
<td>{{range .Installed}}{{.Name}}<br>{{end}}<td>{{range .Loaded}}{{.}}<br>{{end}}<td>{{range $m, $p := .Pulling}}{{$m}}: {{$p}}<br>{{end}}</tr>{{end}}</table>
<h2>Configured models</h2><table><tr><th>Model<th>Type<th>Workers</tr>
{{range .Models}}<tr><td>{{.Name}}<td>{{.Type}}<td>{{range .Workers}}{{.}} {{end}}</tr>{{end}}</table>`))

// Status takes the admin key as a bearer token or as a browser password.
func (h *HubHandler) Status(w http.ResponseWriter, r *http.Request) {
	key := bearer(r)
	if _, pass, ok := r.BasicAuth(); ok {
		key = pass
	}
	if err := h.hub.AuthAdmin(key); err != nil {
		w.Header().Set("WWW-Authenticate", `Basic realm="hivellama"`)
		writeError(w, err)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	statusPage.Execute(w, h.hub.Status())
}
