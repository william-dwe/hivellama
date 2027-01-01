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
	mux.Handle("GET /{$}", http.RedirectHandler("/dashboard", http.StatusFound))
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
	mux.Handle("PUT "+api+"/models/routing", a.SaveRouting())
	mux.Handle("DELETE "+api+"/models/routing", a.ClearRouting())
	mux.Handle("GET "+api+"/session", a.Session())
	mux.Handle("POST "+api+"/login", a.Login())
	mux.Handle("POST "+api+"/logout", a.Logout())
	mux.Handle("PUT "+api+"/password", a.SetPassword())
	mux.Handle("GET "+api+"/keys", a.Keys())
	mux.Handle("POST "+api+"/keys", a.AddKey())
	mux.Handle("POST "+api+"/keys/{name}/rotate", a.RotateKey())
	mux.Handle("DELETE "+api+"/keys/{name}", a.RemoveKey())
	mux.Handle("PATCH "+api+"/keys/{name}", a.ChangeKey())
	mux.Handle("GET "+api+"/settings", a.Settings())
	mux.Handle("PUT "+api+"/settings", a.SaveSettings())
	mux.Handle("DELETE "+api+"/usage", a.ClearUsage())
	mux.Handle("GET "+api+"/adapters", a.Adapters())
	mux.Handle("PUT "+api+"/adapters", a.SaveAdapters())
	mux.Handle("GET "+api+"/usage", a.Usage())
	mux.HandleFunc("GET /hive/download/{platform}", h.Download)
	// A device with no key yet asks to join; the admin approves.
	mux.HandleFunc("POST /hive/join", a.RequestJoin)
	mux.HandleFunc("POST /hive/join/poll", a.CollectJoin)
	mux.Handle("GET "+api+"/joins/{code}", a.Join())
	mux.Handle("POST "+api+"/joins/{code}/approve", a.ApproveJoin())
	mux.Handle("DELETE "+api+"/joins/{code}", a.RejectJoin())
	return middleware.Log(mux)
}

// WorkerRoutes exposes inference only: nothing that manages models.
func WorkerRoutes(h *handler.WorkerHandler) http.Handler {
	mux := http.NewServeMux()
	for path := range entity.Endpoints {
		mux.HandleFunc("POST "+path, h.Inference)
	}
	mux.HandleFunc("POST /hive/show", h.Show)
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
