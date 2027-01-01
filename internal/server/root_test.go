package server

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/william-dwe/hivellama/internal/entity"
	"github.com/william-dwe/hivellama/internal/handler"
)

// noWorker answers only the calls WorkerRoutes makes for requests that miss
// every route; nothing should reach it.
type noWorker struct{}

var errNoKey = errors.New("no key")

func (noWorker) Auth(string) error { return errNoKey }
func (noWorker) Forward(context.Context, string, string, []byte) (*http.Response, func(), error) {
	panic("Forward called")
}
func (noWorker) Show(context.Context, string) (entity.ModelDetails, error) {
	panic("Show called")
}
func (noWorker) Sync(context.Context) error { return nil }
func (noWorker) Drain(context.Context) error { return nil }
func (noWorker) Wait()                      {}

func TestRootRedirect(t *testing.T) {
	r := newAdminRig(t)
	// The hub's root sends visitors to the dashboard.
	req, _ := http.NewRequest("GET", r.url+"/", nil)
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusFound || res.Header.Get("Location") != "/dashboard" {
		t.Errorf("GET /: %d Location=%q, want 302 /dashboard", res.StatusCode, res.Header.Get("Location"))
	}
	// Unknown paths still 404 and the dashboard still answers.
	if code, _, _ := do(t, "GET", r.url+"/nope", "", ""); code != 404 {
		t.Errorf("GET /nope: %d, want 404", code)
	}
	if code, _, _ := do(t, "GET", r.url+"/dashboard", "", ""); code != 200 {
		t.Errorf("GET /dashboard: %d, want 200", code)
	}
	// The models endpoint keeps demanding a key.
	if code, _, _ := do(t, "GET", r.url+"/v1/models", "", ""); code != 401 {
		t.Errorf("GET /v1/models: %d, want 401", code)
	}
	// WorkerRoutes is untouched: its root is still a plain 404.
	ws := httptest.NewServer(WorkerRoutes(handler.NewWorkerHandler(noWorker{})))
	t.Cleanup(ws.Close)
	if code, _, _ := do(t, "GET", ws.URL+"/", "", ""); code != 404 {
		t.Errorf("worker GET /: %d, want 404", code)
	}
}
