// Package errorlist holds errors passed between layers.
package errorlist

import "errors"

var (
	ErrUnauthorized  = errors.New("invalid or missing key")
	ErrUnknownModel  = errors.New("model is not configured")
	ErrWrongType     = errors.New("model does not serve this endpoint")
	ErrNoWorker      = errors.New("no online worker has this model")
	ErrBadReport     = errors.New("invalid worker report")
	ErrWorkerExists  = errors.New("worker already exists")
	ErrUnknownWorker = errors.New("unknown worker")
	ErrBusy          = errors.New("worker is at its parallel request limit")
	ErrOverLimit     = errors.New("model is not available within this worker's limits")
	ErrExposed       = errors.New("Ollama is reachable beyond this machine")
)
