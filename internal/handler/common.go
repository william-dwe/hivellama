// Package handler turns HTTP requests into usecase calls.
package handler

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/william-dwe/hivellama/internal/errorlist"
)

// maxBody is Ollama's own limit for decision requests with images.
const maxBody = 32 << 20

func bearer(r *http.Request) string {
	key, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok {
		return ""
	}
	return key
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

// writeError answers in OpenAI's error shape.
func writeError(w http.ResponseWriter, err error) int {
	status := http.StatusBadGateway
	var tooBig *http.MaxBytesError
	switch {
	case errors.Is(err, errorlist.ErrUnauthorized):
		status = http.StatusUnauthorized
	case errors.Is(err, errorlist.ErrBusy):
		status = http.StatusTooManyRequests
	case errors.Is(err, errorlist.ErrUnknownModel), errors.Is(err, errorlist.ErrOverLimit):
		status = http.StatusNotFound
	case errors.Is(err, errorlist.ErrWrongType), errors.Is(err, errorlist.ErrBadReport):
		status = http.StatusBadRequest
	case errors.Is(err, errorlist.ErrNoWorker), errors.Is(err, errorlist.ErrExposed):
		status = http.StatusServiceUnavailable
	case errors.As(err, &tooBig):
		status = http.StatusRequestEntityTooLarge
	}
	msg := err.Error()
	if status == http.StatusBadGateway && !errors.Is(err, errorlist.ErrWorkersFailed) {
		msg = "upstream request failed" // don't leak internal addresses
	}
	writeJSON(w, status, map[string]any{"error": map[string]string{"message": msg, "type": "hive_error"}})
	return status
}

func readBody(w http.ResponseWriter, r *http.Request) ([]byte, error) {
	return io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
}

// relay copies the reply through, flushing so streamed tokens arrive at once.
func relay(w http.ResponseWriter, res *http.Response) {
	if ct := res.Header.Get("Content-Type"); ct != "" {
		w.Header().Set("Content-Type", ct)
	}
	w.WriteHeader(res.StatusCode)
	rc := http.NewResponseController(w)
	buf := make([]byte, 32<<10)
	for {
		n, err := res.Body.Read(buf)
		if n > 0 {
			if _, werr := w.Write(buf[:n]); werr != nil {
				return
			}
			rc.Flush()
		}
		if err != nil {
			if err != io.EOF {
				// Cut the connection so a truncated reply isn't taken as whole.
				panic(http.ErrAbortHandler)
			}
			return
		}
	}
}
