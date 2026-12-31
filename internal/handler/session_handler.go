package handler

import (
	"net/http"
	"strconv"

	"github.com/william-dwe/hivellama/internal/entity"
	"github.com/william-dwe/hivellama/internal/errorlist"
)

// cookie is not marked Secure: the hub speaks plain HTTP inside the tailnet,
// which Tailscale encrypts.
func cookie(value string, maxAge int) *http.Cookie {
	return &http.Cookie{Name: sessionCookie, Value: value, Path: "/hive", MaxAge: maxAge,
		HttpOnly: true, SameSite: http.SameSiteStrictMode}
}

func (h *AdminHandler) Session() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		set, err := h.manage.PasswordSet()
		if err != nil {
			writeAPIError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"signed_in": h.session(r) != "", "password_set": set})
	}
}

func (h *AdminHandler) Login() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		var in struct {
			Password string `json:"password"`
		}
		if r.Header.Get(csrfHeader) == "" || decode(w, r, &in) != nil {
			writeAPIError(w, errorlist.ErrUnauthorized)
			return
		}
		token, lifetime, err := h.manage.Login(in.Password, source(r))
		if err != nil {
			writeAPIError(w, err)
			return
		}
		http.SetCookie(w, cookie(token, int(lifetime.Seconds())))
		w.WriteHeader(http.StatusNoContent)
	}
}

func (h *AdminHandler) Logout() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if token := h.session(r); token != "" {
			h.manage.Logout(token)
			http.SetCookie(w, cookie("", -1))
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

func (h *AdminHandler) SetPassword() http.HandlerFunc {
	return h.admin(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Password string `json:"password"`
		}
		if decode(w, r, &in) != nil {
			writeAPIError(w, errorlist.ErrWeakPassword)
			return
		}
		if err := h.manage.SetPassword(in.Password, h.session(r), source(r)); err != nil {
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
		list, err := h.manage.ListKeys()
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
		key, err := h.manage.AddKey(in.Name, in.Access, source(r))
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
		if err := h.manage.ChangeKey(r.PathValue("name"), in.Enabled, in.Access, source(r)); err != nil {
			writeAPIError(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
}

func (h *AdminHandler) RotateKey() http.HandlerFunc {
	return h.admin(func(w http.ResponseWriter, r *http.Request) {
		name := r.PathValue("name")
		key, err := h.manage.RotateKey(name, source(r))
		if err != nil {
			writeAPIError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, newKey{name, key})
	})
}

func (h *AdminHandler) RemoveKey() http.HandlerFunc {
	return h.admin(func(w http.ResponseWriter, r *http.Request) {
		if err := h.manage.RemoveKey(r.PathValue("name"), source(r)); err != nil {
			writeAPIError(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
}

func (h *AdminHandler) Adapters() http.HandlerFunc {
	return h.admin(func(w http.ResponseWriter, r *http.Request) {
		a, err := h.manage.Adapters()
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
		if err := h.manage.SaveAdapters(in, source(r)); err != nil {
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
		writeJSON(w, http.StatusOK, h.manage.Settings())
	})
}

func (h *AdminHandler) SaveSettings() http.HandlerFunc {
	return h.admin(func(w http.ResponseWriter, r *http.Request) {
		var in entity.Settings
		if decode(w, r, &in) != nil {
			writeAPIError(w, errorlist.ErrInvalidSettings)
			return
		}
		if err := h.manage.SaveSettings(in, source(r)); err != nil {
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
