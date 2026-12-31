package server

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/william-dwe/hivellama/internal/entity"
)

func (r *adminRig) device(path, body string) (int, string) {
	r.t.Helper()
	res, err := http.Post(r.url+path, "application/json", strings.NewReader(body))
	if err != nil {
		r.t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(b)
}

func (r *adminRig) ask(name string) (code, token string) {
	r.t.Helper()
	status, body := r.device("/hive/join", `{"name":"`+name+`"}`)
	var out struct{ Code, Token string }
	if json.Unmarshal([]byte(body), &out); status != 201 || out.Code == "" || out.Token == "" {
		r.t.Fatalf("join %s: %d %s", name, status, body)
	}
	return out.Code, out.Token
}

func (r *adminRig) collect(token string) (int, string) {
	r.t.Helper()
	status, body := r.device("/hive/join/poll", `{"token":"`+token+`"}`)
	var out struct{ Key string }
	json.Unmarshal([]byte(body), &out)
	return status, out.Key
}

func (r *adminRig) knows(name, key string) bool {
	r.t.Helper()
	k, err := r.keys.Load()
	if err != nil {
		r.t.Fatal(err)
	}
	return k.Workers[name] == key
}

func TestJoinHive(t *testing.T) {
	r := newAdminRig(t)
	code, token := r.ask("beta")

	// Neither the code nor anyone but the admin gets anywhere.
	if status, _ := r.collect(code); status == 200 {
		t.Error("the code collects a key")
	}
	r.want(401, "", "POST", "/joins/"+code+"/approve", "", "", "")
	r.want(401, "", "GET", "/joins/"+code, "", "", "")
	r.want(403, "", "POST", "/joins/"+code+"/approve", r.viewer, "", "")
	if status, key := r.collect(token); status != 202 || key != "" {
		t.Errorf("before approval: %d %q", status, key)
	}

	var j entity.PendingWorker
	json.Unmarshal([]byte(r.want(200, "", "GET", "/joins/"+code, r.admin, "", "")), &j)
	if j.Name != "beta" || j.Replaces || j.Approved || j.Address == "" {
		t.Errorf("request: %+v", j)
	}
	r.want(204, "", "POST", "/joins/"+code+"/approve", r.admin, "", "")
	status, key := r.collect(token)
	if status != 200 || !r.knows("beta", key) {
		t.Fatalf("after approval: %d %q", status, key)
	}
	if status, _ := r.collect(token); status != 404 {
		t.Error("collected twice:", status)
	}

	// An existing name keeps its key until the new one is collected.
	code, token = r.ask("alpha")
	json.Unmarshal([]byte(r.want(200, "", "GET", "/joins/"+code, r.admin, "", "")), &j)
	if !j.Replaces || !r.knows("alpha", r.alpha) {
		t.Errorf("replacing: %+v", j)
	}
	r.want(204, "", "POST", "/joins/"+code+"/approve", r.admin, "", "")
	if _, key := r.collect(token); key == r.alpha || !r.knows("alpha", key) {
		t.Error("key not replaced")
	}

	code, token = r.ask("gamma")
	r.want(204, "", "DELETE", "/joins/"+code, r.admin, "", "")
	if status, _ := r.collect(token); status != 404 {
		t.Error("rejected:", status)
	}

	code, token = r.ask("delta")
	r.clock = r.clock.Add(entity.JoinLifetime + time.Second)
	r.want(404, "", "POST", "/joins/"+code+"/approve", r.admin, "", "")
	if status, _ := r.collect(token); status != 404 {
		t.Error("expired:", status)
	}
}

func TestJoinHiveIsBounded(t *testing.T) {
	r := newAdminRig(t)
	if status, _ := r.device("/hive/join", `{"name":"Bad_Name"}`); status != 400 {
		t.Error("bad name:", status)
	}
	res, _ := http.Post(r.url+"/hive/join", "text/plain", strings.NewReader(`{"name":"beta"}`))
	if res.Body.Close(); res.StatusCode == 201 {
		t.Error("accepted without a JSON content type")
	}
	first, _ := r.ask("beta")
	r.ask("beta")
	r.want(404, "", "GET", "/joins/"+first, r.admin, "", "") // replaced
	for range 3 {
		r.ask("beta")
	}
	if status, _ := r.device("/hive/join", `{"name":"beta"}`); status != 429 {
		t.Error("not limited:", status)
	}
}
