package handler

import (
	"bytes"
	"embed"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"

	"github.com/william-dwe/hivellama/internal/entity"
	"github.com/william-dwe/hivellama/internal/errorlist"
	"github.com/william-dwe/hivellama/internal/usecase"
)

// AdminHandler serves the admin API and the dashboard that uses it.
type AdminHandler struct {
	hub       usecase.HubUsecase
	dashboard usecase.DashboardUsecase
	usage     usecase.UsageUsecase
	join      usecase.JoinHiveUsecase
	proxies   []netip.Prefix // trusted reverse proxies
}

func NewAdminHandler(h usecase.HubUsecase, m usecase.DashboardUsecase, u usecase.UsageUsecase, j usecase.JoinHiveUsecase, trusted ...netip.Prefix) *AdminHandler {
	return &AdminHandler{hub: h, dashboard: m, usage: u, join: j, proxies: trusted}
}

// The page is built from web/ into dashboard/dist. A build without it still
// compiles, and says so when the dashboard is opened.
//
//go:embed all:dashboard
var dashboard embed.FS

const notBuilt = "The dashboard is not part of this build. Run `npm ci && npm run build` in web/, then build again."

// Dashboard serves the page and its files. They hold no data, so no key.
func (h *AdminHandler) Dashboard(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("file")
	if name == "" {
		name = "index.html"
	}
	w.Header().Set("Content-Security-Policy", "default-src 'self'; frame-ancestors 'none'")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-cache")
	if _, err := fs.Stat(dashboard, "dashboard/dist/index.html"); err != nil && name == "index.html" {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		io.WriteString(w, notBuilt)
		return
	}
	http.ServeFileFS(w, r, dashboard, "dashboard/dist/"+name)
}

func source(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// client is the address that the limits on sign-ins, keys and join requests
// count, and that an approval shows. It is for nothing that connects back.
func (h *AdminHandler) client(r *http.Request) string {
	return entity.ClientAddress(source(r), r.Header.Values("X-Forwarded-For"), h.proxies)
}

var apiErrors = []struct {
	err    error
	status int
	code   string
}{
	{errorlist.ErrInvalidName, http.StatusBadRequest, "invalid_name"},
	{errorlist.ErrInvalidModel, http.StatusBadRequest, "invalid_model"},
	{errorlist.ErrUnauthorized, http.StatusUnauthorized, "unauthorized"},
	{errorlist.ErrReadOnlyKey, http.StatusForbidden, "read_only_key"},
	{errorlist.ErrUnknownWorker, http.StatusNotFound, "unknown_worker"},
	{errorlist.ErrUnknownModel, http.StatusNotFound, "unknown_model"},
	{errorlist.ErrWorkerExists, http.StatusConflict, "worker_exists"},
	{errorlist.ErrStaleRevision, http.StatusPreconditionFailed, "stale_revision"},
	{errorlist.ErrRevisionRequired, http.StatusPreconditionRequired, "revision_required"},
	{errorlist.ErrTooManyAttempts, http.StatusTooManyRequests, "too_many_attempts"},
	{errorlist.ErrWeakPassword, http.StatusBadRequest, "weak_password"},
	{errorlist.ErrInvalidKeyName, http.StatusBadRequest, "invalid_key_name"},
	{errorlist.ErrKeyExists, http.StatusConflict, "key_exists"},
	{errorlist.ErrUnknownKey, http.StatusNotFound, "unknown_key"},
	{errorlist.ErrInvalidAdapter, http.StatusBadRequest, "invalid_adapter"},
	{errorlist.ErrInvalidAccess, http.StatusBadRequest, "invalid_access"},
	{errorlist.ErrInvalidRouting, http.StatusBadRequest, "invalid_routing"},
	{errorlist.ErrRoutingDamaged, http.StatusConflict, "routing_damaged"},
	{errorlist.ErrInvalidSettings, http.StatusBadRequest, "invalid_settings"},
	{errorlist.ErrUnknownJoin, http.StatusNotFound, "unknown_join"},
}

func writeAPIError(w http.ResponseWriter, err error) {
	status, code, msg := http.StatusInternalServerError, "internal", "internal error"
	for _, e := range apiErrors {
		if errors.Is(err, e.err) {
			status, code, msg = e.status, e.code, err.Error()
			break
		}
	}
	switch status {
	case http.StatusInternalServerError:
		slog.Error("admin API", "error", err)
	case http.StatusTooManyRequests:
		w.Header().Set("Retry-After", "60")
	}
	writeJSON(w, status, map[string]any{"error": map[string]string{"type": "hive_error", "code": code, "message": msg}})
}

const (
	sessionCookie = "hive_session"
	// Sent by the dashboard with its cookie. Another site cannot add it without
	// a preflight, which the hub never grants; SameSite alone would let a page
	// on another port of this host through.
	csrfHeader = "X-Hive"
)

// session is the signed-in dashboard's token, or "".
func (h *AdminHandler) session(r *http.Request) string {
	c, err := r.Cookie(sessionCookie)
	if err != nil || r.Header.Get(csrfHeader) == "" || !h.dashboard.SignedIn(c.Value) {
		return ""
	}
	return c.Value
}

// guard lets a signed-in dashboard through, else checks the key.
func (h *AdminHandler) guard(check func(key, source string) error, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store") // replies can carry keys
		if bearer(r) != "" || h.session(r) == "" {
			if err := check(bearer(r), h.client(r)); err != nil {
				writeAPIError(w, err)
				return
			}
		}
		next(w, r)
	}
}

// admin is guard for what only the admin may see or change.
func (h *AdminHandler) admin(next http.HandlerFunc) http.HandlerFunc {
	return h.guard(h.dashboard.AuthWrite, next)
}

func (h *AdminHandler) Overview() http.HandlerFunc {
	return h.guard(h.dashboard.AuthRead, func(w http.ResponseWriter, r *http.Request) {
		o, err := h.hub.Overview()
		if err != nil {
			writeAPIError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, o)
	})
}

// decode reads exactly one JSON object with no fields it doesn't know.
func decode(w http.ResponseWriter, r *http.Request, v any) error {
	b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 64<<10))
	if err != nil {
		return err
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		return err
	}
	if _, err := d.Token(); err != io.EOF {
		return errors.New("more than one JSON value")
	}
	return nil
}

func (h *AdminHandler) AddWorker() http.HandlerFunc {
	return h.admin(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Name string `json:"name"`
		}
		if decode(w, r, &in) != nil {
			writeAPIError(w, errorlist.ErrInvalidName)
			return
		}
		key, err := h.dashboard.AddWorker(in.Name, source(r))
		if err != nil {
			writeAPIError(w, err)
			return
		}
		writeJSON(w, http.StatusCreated, map[string]string{"name": in.Name, "key": key})
	})
}

func (h *AdminHandler) RotateWorker() http.HandlerFunc {
	return h.admin(func(w http.ResponseWriter, r *http.Request) {
		name := r.PathValue("name")
		key, err := h.dashboard.RotateWorker(name, source(r))
		if err != nil {
			writeAPIError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"name": name, "key": key})
	})
}

func (h *AdminHandler) RemoveWorker() http.HandlerFunc {
	return h.admin(func(w http.ResponseWriter, r *http.Request) {
		if err := h.dashboard.RemoveWorker(r.PathValue("name"), source(r)); err != nil {
			writeAPIError(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
}

// ifMatch takes the revision bare or quoted like an ETag.
func ifMatch(r *http.Request) string { return strings.Trim(r.Header.Get("If-Match"), `"`) }

func (h *AdminHandler) PutModel() http.HandlerFunc {
	return h.admin(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Name       string           `json:"name"`
			Type       entity.ModelType `json:"type"`
			Workers    []string         `json:"workers"`
			KeepLoaded bool             `json:"keep_loaded"`
			SizeGB     float64          `json:"size_gb"`
		}
		if err := decode(w, r, &in); err != nil {
			writeAPIError(w, errorlist.ErrInvalidModel)
			return
		}
		rev, err := h.dashboard.PutModel(ifMatch(r), entity.Model{
			Name: in.Name, Type: in.Type, Workers: in.Workers, KeepLoaded: in.KeepLoaded, SizeGB: in.SizeGB,
		}, source(r))
		if err != nil {
			writeAPIError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"revision": rev})
	})
}

func (h *AdminHandler) DeleteModel() http.HandlerFunc {
	return h.admin(func(w http.ResponseWriter, r *http.Request) {
		if _, err := h.dashboard.DeleteModel(ifMatch(r), r.URL.Query().Get("name"), source(r)); err != nil {
			writeAPIError(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
}

func (h *AdminHandler) SaveRouting() http.HandlerFunc {
	return h.admin(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Name string `json:"name"`
			entity.Routing
		}
		if decode(w, r, &in) != nil {
			writeAPIError(w, errorlist.ErrInvalidRouting)
			return
		}
		if err := h.dashboard.SaveRouting(in.Name, in.Routing, source(r)); err != nil {
			writeAPIError(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
}

func (h *AdminHandler) ClearRouting() http.HandlerFunc {
	return h.admin(func(w http.ResponseWriter, r *http.Request) {
		if err := h.dashboard.ClearRouting(r.URL.Query().Get("name"), source(r)); err != nil {
			writeAPIError(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
}

type keyView struct {
	Name    string `json:"name"`
	Key     string `json:"key"`
	Access  string `json:"access"`
	Enabled bool   `json:"enabled"`
	BuiltIn bool   `json:"built_in"`
}

type newKey struct {
	Name string `json:"name"`
	Key  string `json:"key"`
}

func (h *AdminHandler) Keys() http.HandlerFunc {
	return h.admin(func(w http.ResponseWriter, r *http.Request) {
		list, err := h.dashboard.ListKeys()
		if err != nil {
			writeAPIError(w, err)
			return
		}
		keys := []keyView{}
		for _, k := range list {
			keys = append(keys, keyView{k.Name, k.Key, k.Access, k.Enabled, k.BuiltIn})
		}
		writeJSON(w, http.StatusOK, map[string]any{"keys": keys})
	})
}

func (h *AdminHandler) AddKey() http.HandlerFunc {
	return h.admin(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Name   string `json:"name"`
			Access string `json:"access"`
		}
		if decode(w, r, &in) != nil {
			writeAPIError(w, errorlist.ErrInvalidKeyName)
			return
		}
		key, err := h.dashboard.AddKey(in.Name, in.Access, source(r))
		if err != nil {
			writeAPIError(w, err)
			return
		}
		writeJSON(w, http.StatusCreated, newKey{in.Name, key})
	})
}

func (h *AdminHandler) ChangeKey() http.HandlerFunc {
	return h.admin(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Enabled *bool  `json:"enabled"`
			Access  string `json:"access"`
		}
		if decode(w, r, &in) != nil {
			writeAPIError(w, errorlist.ErrInvalidAccess)
			return
		}
		if err := h.dashboard.ChangeKey(r.PathValue("name"), in.Enabled, in.Access, source(r)); err != nil {
			writeAPIError(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
}

func (h *AdminHandler) RotateKey() http.HandlerFunc {
	return h.admin(func(w http.ResponseWriter, r *http.Request) {
		name := r.PathValue("name")
		key, err := h.dashboard.RotateKey(name, source(r))
		if err != nil {
			writeAPIError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, newKey{name, key})
	})
}

func (h *AdminHandler) RemoveKey() http.HandlerFunc {
	return h.admin(func(w http.ResponseWriter, r *http.Request) {
		if err := h.dashboard.RemoveKey(r.PathValue("name"), source(r)); err != nil {
			writeAPIError(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
}

func (h *AdminHandler) Adapters() http.HandlerFunc {
	return h.admin(func(w http.ResponseWriter, r *http.Request) {
		a, err := h.dashboard.Adapters()
		if err != nil {
			writeAPIError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, a)
	})
}

func (h *AdminHandler) SaveAdapters() http.HandlerFunc {
	return h.admin(func(w http.ResponseWriter, r *http.Request) {
		var in entity.Adapters
		if decode(w, r, &in) != nil {
			writeAPIError(w, errorlist.ErrInvalidAdapter)
			return
		}
		if err := h.dashboard.SaveAdapters(in, source(r)); err != nil {
			writeAPIError(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
}

func (h *AdminHandler) Usage() http.HandlerFunc {
	return h.admin(func(w http.ResponseWriter, r *http.Request) {
		days, err := strconv.Atoi(r.URL.Query().Get("days"))
		if err != nil {
			days = 7
		}
		writeJSON(w, http.StatusOK, h.usage.Usage(days))
	})
}

func (h *AdminHandler) Settings() http.HandlerFunc {
	return h.admin(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, h.dashboard.Settings())
	})
}

func (h *AdminHandler) SaveSettings() http.HandlerFunc {
	return h.admin(func(w http.ResponseWriter, r *http.Request) {
		var in entity.Settings
		if decode(w, r, &in) != nil {
			writeAPIError(w, errorlist.ErrInvalidSettings)
			return
		}
		if err := h.dashboard.SaveSettings(in, source(r)); err != nil {
			writeAPIError(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
}

func (h *AdminHandler) ClearUsage() http.HandlerFunc {
	return h.admin(func(w http.ResponseWriter, r *http.Request) {
		if err := h.usage.Clear(); err != nil {
			writeAPIError(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
}

// The two calls of a device that has no key yet. They require a JSON content
// type, which a page on another site cannot send without the hub's leave.
func joinRequest(w http.ResponseWriter, r *http.Request, v any) bool {
	w.Header().Set("Cache-Control", "no-store")
	if r.Header.Get("Content-Type") != "application/json" || decode(w, r, v) != nil {
		writeAPIError(w, errorlist.ErrUnauthorized)
		return false
	}
	return true
}

func (h *AdminHandler) RequestJoin(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name string `json:"name"`
	}
	if !joinRequest(w, r, &in) {
		return
	}
	j, token, err := h.join.Request(in.Name, h.client(r))
	if err != nil {
		writeAPIError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"code": j.Code, "token": token,
		"expires_in": int(entity.JoinLifetime.Seconds())})
}

// CollectJoin answers 202 until the request is approved.
func (h *AdminHandler) CollectJoin(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Token string `json:"token"`
	}
	if !joinRequest(w, r, &in) {
		return
	}
	name, key, err := h.join.Collect(in.Token, source(r))
	switch {
	case err != nil:
		writeAPIError(w, err)
	case key == "":
		writeJSON(w, http.StatusAccepted, map[string]string{"state": "waiting"})
	default:
		writeJSON(w, http.StatusOK, newKey{name, key})
	}
}

func (h *AdminHandler) Join() http.HandlerFunc {
	return h.admin(func(w http.ResponseWriter, r *http.Request) {
		j, err := h.join.Get(r.PathValue("code"))
		if err != nil {
			writeAPIError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, j)
	})
}

func (h *AdminHandler) ApproveJoin() http.HandlerFunc { return h.decide(h.join.Approve) }

func (h *AdminHandler) RejectJoin() http.HandlerFunc { return h.decide(h.join.Reject) }

func (h *AdminHandler) decide(do func(code, source string) error) http.HandlerFunc {
	return h.admin(func(w http.ResponseWriter, r *http.Request) {
		if err := do(r.PathValue("code"), source(r)); err != nil {
			writeAPIError(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
}
