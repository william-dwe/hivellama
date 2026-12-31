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

// HubRoutes lists everything the hub answers; all but the dashboard's static
// files check a key.
func HubRoutes(h *handler.HubHandler, a *handler.AdminHandler) http.Handler {
	mux := http.NewServeMux()
	for path := range entity.Endpoints {
		mux.HandleFunc("POST "+path, h.Inference)
	}
	mux.HandleFunc("GET /v1/models", h.Models)
	mux.HandleFunc("POST /hive/checkin", h.Checkin)
	mux.Handle("GET /status", http.RedirectHandler("/dashboard", http.StatusFound))
	mux.HandleFunc("GET /dashboard", a.Dashboard)
	mux.HandleFunc("GET /dashboard/{file}", a.Dashboard)
	const api = "/hive/api/v1"
	mux.Handle("GET "+api+"/overview", a.Overview())
	mux.Handle("POST "+api+"/workers", a.AddWorker())
	mux.Handle("POST "+api+"/workers/{name}/key", a.RotateWorker())
	mux.Handle("DELETE "+api+"/workers/{name}", a.RemoveWorker())
	mux.Handle("PUT "+api+"/models", a.PutModel())
	mux.Handle("DELETE "+api+"/models", a.DeleteModel())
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
