// Package middleware holds request logging.
package middleware

import (
	"log/slog"
	"net/http"
	"time"
)

type recorder struct {
	http.ResponseWriter
	status int
}

func (r *recorder) WriteHeader(s int) { r.status = s; r.ResponseWriter.WriteHeader(s) }

func (r *recorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

// Log records method, path, status and time: never headers or bodies.
func Log(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		start, rec := time.Now(), &recorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, req)
		// Workers and dashboards poll these every few seconds.
		polled := req.URL.Path == "/hive/checkin" || req.URL.Path == "/hive/api/v1/overview"
		// A device waiting to be approved asks just as often.
		waiting := req.URL.Path == "/hive/join/poll" && rec.status == http.StatusAccepted
		if !waiting && (!polled || rec.status != http.StatusOK) {
			slog.Info("request", "method", req.Method, "path", req.URL.Path, "status", rec.status, "ms", time.Since(start).Milliseconds())
		}
	})
}
