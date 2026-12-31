// Package server wires the layers together.
package server

import (
	"context"
	"errors"
	"net"
	"net/http"
	"time"

	"github.com/william-dwe/hivellama/internal/entity"
	"github.com/william-dwe/hivellama/internal/handler"
	"github.com/william-dwe/hivellama/internal/middleware"
)

// HubRoutes lists everything the hub answers; each handler checks a key.
func HubRoutes(h *handler.HubHandler) http.Handler {
	mux := http.NewServeMux()
	for path := range entity.Endpoints {
		mux.HandleFunc("POST "+path, h.Inference)
	}
	mux.HandleFunc("GET /v1/models", h.Models)
	mux.HandleFunc("POST /hive/checkin", h.Checkin)
	mux.HandleFunc("GET /status", h.Status)
	mux.HandleFunc("GET /hive/download/{platform}", h.Download)
	return middleware.Log(mux)
}

// WorkerRoutes exposes inference only: nothing that manages models.
func WorkerRoutes(h *handler.WorkerHandler) http.Handler {
	mux := http.NewServeMux()
	for path := range entity.Endpoints {
		mux.HandleFunc("POST "+path, h.Inference)
	}
	return middleware.Log(mux)
}

func serve(ctx context.Context, l net.Listener, h http.Handler) error {
	srv := &http.Server{Handler: h, ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 2 * time.Minute, IdleTimeout: 2 * time.Minute}
	done := make(chan error, 1)
	go func() {
		<-ctx.Done()
		c, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		done <- srv.Shutdown(c)
	}()
	if err := srv.Serve(l); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return <-done
}
