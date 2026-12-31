// Package errorlist holds errors passed between layers.
package errorlist

import "errors"

var (
	ErrUnauthorized  = errors.New("invalid or missing key")
	ErrUnknownModel  = errors.New("model is not configured")
	ErrWrongType     = errors.New("model does not serve this endpoint")
	ErrNoWorker      = errors.New("no online worker has this model")
	ErrWorkersFailed = errors.New("every worker that has this model failed to answer")
	ErrBadReport     = errors.New("invalid worker report")
	ErrWorkerExists  = errors.New("worker already exists")
	ErrUnknownWorker = errors.New("unknown worker")
	ErrBusy          = errors.New("worker is at its parallel request limit")
	ErrOverLimit     = errors.New("model is not available within this worker's limits")
	ErrExposed       = errors.New("Ollama is reachable beyond this machine")

	ErrInvalidName      = errors.New("worker name must be lowercase letters, digits and dashes")
	ErrInvalidModel     = errors.New("invalid model")
	ErrReadOnlyKey      = errors.New("this key may only read the overview")
	ErrStaleRevision    = errors.New("the models changed; read the overview again")
	ErrRevisionRequired = errors.New("send the revision in If-Match")
	ErrTooManyAttempts  = errors.New("too many failed attempts; try again in a minute")
	ErrWeakPassword     = errors.New("the password needs at least 8 characters")
	ErrKeyExists        = errors.New("a key with that name already exists")
	ErrUnknownKey       = errors.New("unknown key")
	ErrInvalidKeyName   = errors.New("key name must be lowercase letters, digits and dashes")
	ErrUnknownJoin      = errors.New("no such request; it was rejected, used or has expired")
	ErrInvalidAdapter   = errors.New("invalid adapter")
	ErrInvalidAccess    = errors.New("permission must be inference or viewer, and the built-in keys keep theirs")
	ErrInvalidRouting   = errors.New("mode must be fallback or round_robin, and each worker may be listed once")
	ErrRoutingDamaged   = errors.New("routing.json in the hub's data directory is damaged; repair or remove it")
	ErrInvalidSettings  = errors.New("a sign-in lasts 1 to 720 hours and usage is kept 1 to 90 days")
)
