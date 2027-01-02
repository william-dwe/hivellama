package handler

import (
	"net/http"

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
		set, err := h.dashboard.PasswordSet()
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
		token, lifetime, err := h.dashboard.Login(in.Password, h.client(r))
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
			h.dashboard.Logout(token)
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
		if err := h.dashboard.SetPassword(in.Password, h.session(r), source(r)); err != nil {
			writeAPIError(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
}
