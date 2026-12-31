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

// browser calls the admin API the way the dashboard does: by cookie.
func browser(t *testing.T, base, method, path, cookie, body string, header bool) (int, string, *http.Response) {
	t.Helper()
	req, _ := http.NewRequest(method, base+"/hive/api/v1"+path, strings.NewReader(body))
	if header {
		req.Header.Set("X-Hive", "1")
	}
	if cookie != "" {
		req.AddCookie(&http.Cookie{Name: "hive_session", Value: cookie})
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(b), res
}

func login(t *testing.T, base, secret string) (int, string) {
	t.Helper()
	code, _, res := browser(t, base, "POST", "/login", "", `{"password":"`+secret+`"}`, true)
	for _, c := range res.Cookies() {
		if c.Name == "hive_session" {
			if !c.HttpOnly || c.SameSite != http.SameSiteStrictMode {
				t.Errorf("cookie is not protected: %+v", c)
			}
			return code, c.Value
		}
	}
	return code, ""
}

func TestSignInAndPassword(t *testing.T) {
	r := newAdminRig(t)
	code, first := login(t, r.url, r.admin) // no password yet: the admin key opens it
	if code != 204 || first == "" {
		t.Fatalf("admin key: %d", code)
	}
	if code, _, _ := browser(t, r.url, "GET", "/keys", first, "", false); code != 401 {
		t.Errorf("cookie without the header (another site): %d", code)
	}
	if code, body, _ := browser(t, r.url, "PUT", "/password", first, `{"password":"short"}`, true); code != 400 {
		t.Errorf("short password: %d %s", code, body)
	}
	_, other := login(t, r.url, r.admin)
	if code, body, _ := browser(t, r.url, "PUT", "/password", first, `{"password":"correct horse"}`, true); code != 204 {
		t.Fatalf("set password: %d %s", code, body)
	}
	if code, _, _ := browser(t, r.url, "GET", "/keys", other, "", true); code != 401 {
		t.Errorf("other sessions survive a new password: %d", code)
	}
	code, second := login(t, r.url, "correct horse")
	if code != 204 {
		t.Fatalf("password: %d", code)
	}
	for _, secret := range []string{"wrong password", r.viewer, r.client, r.alpha} {
		if code, _ := login(t, r.url, secret); code != 401 {
			t.Errorf("signed in with %q: %d", secret, code)
		}
	}
	browser(t, r.url, "POST", "/logout", second, "", true)
	if code, _, _ := browser(t, r.url, "GET", "/keys", second, "", true); code != 401 {
		t.Errorf("signed out session: %d", code)
	}
	r.clock = r.clock.Add(25 * time.Hour)
	if code, _, _ := browser(t, r.url, "GET", "/keys", first, "", true); code != 401 {
		t.Errorf("expired session: %d", code)
	}
}

func TestSignInIsRateLimited(t *testing.T) {
	r := newAdminRig(t)
	for range 10 {
		login(t, r.url, "guess")
	}
	if code, _ := login(t, r.url, r.admin); code != 429 {
		t.Errorf("after ten guesses: %d", code)
	}
}

func TestClientKeys(t *testing.T) {
	r := newAdminRig(t)
	for _, path := range []string{"/keys", "/adapters", "/usage"} {
		r.want(403, "read_only_key", "GET", path, r.viewer, "", "")
	}
	var made struct{ Key string }
	json.Unmarshal([]byte(r.want(201, "", "POST", "/keys", r.admin, "", `{"name":"laptop","access":"inference"}`)), &made)
	r.want(409, "key_exists", "POST", "/keys", r.admin, "", `{"name":"laptop","access":"inference"}`)
	r.want(400, "invalid_key_name", "POST", "/keys", r.admin, "", `{"name":"viewer","access":"viewer"}`)
	r.want(400, "invalid_access", "POST", "/keys", r.admin, "", `{"name":"boss","access":"admin"}`)
	opens := func(key string, want int) {
		t.Helper()
		if code, _, _ := do(t, "GET", r.url+"/v1/models", key, ""); code != want {
			t.Errorf("models with %q: %d, want %d", key, code, want)
		}
	}
	opens(made.Key, 200)
	opens(r.client, 200)
	// Off and on again.
	r.want(204, "", "PATCH", "/keys/laptop", r.admin, "", `{"enabled":false}`)
	opens(made.Key, 401)
	r.want(204, "", "PATCH", "/keys/laptop", r.admin, "", `{"enabled":true}`)
	opens(made.Key, 200)
	// As a viewer key it reads the overview and no longer uses models.
	r.want(204, "", "PATCH", "/keys/laptop", r.admin, "", `{"access":"viewer"}`)
	opens(made.Key, 401)
	r.want(200, "", "GET", "/overview", made.Key, "", "")
	r.want(403, "read_only_key", "GET", "/keys", made.Key, "", "")
	r.want(204, "", "PATCH", "/keys/viewer", r.admin, "", `{"enabled":false}`)
	r.want(401, "unauthorized", "GET", "/overview", r.viewer, "", "")
	r.want(400, "invalid_access", "PATCH", "/keys/default", r.admin, "", `{"access":"viewer"}`)
	r.want(404, "unknown_key", "PATCH", "/keys/nobody", r.admin, "", `{"enabled":false}`)
	r.want(204, "", "DELETE", "/keys/laptop", r.admin, "", "")
	r.want(404, "unknown_key", "DELETE", "/keys/default", r.admin, "", "")
	r.want(200, "", "POST", "/keys/default/rotate", r.admin, "", "")
	opens(r.client, 401)
}

func (r *rig) post(t *testing.T, body string) (int, string, http.Header) {
	return do(t, "POST", r.hub.URL+"/v1/chat/completions", r.client, body)
}

func (r *rig) api(t *testing.T, method, path, body string) (int, string) {
	key, _ := r.admin.AdminKey()
	code, reply, _ := do(t, method, r.hub.URL+"/hive/api/v1"+path, key, body)
	return code, reply
}

func (r *rig) usage(t *testing.T) (u entity.Usage) {
	_, body := r.api(t, "GET", "/usage", "")
	if err := json.Unmarshal([]byte(body), &u); err != nil {
		t.Fatal(err, body)
	}
	return u
}

func TestUsageIsCounted(t *testing.T) {
	r := newRig(t)
	r.sync(t)
	// The client did not ask for counts in the stream, so it gets none.
	_, body, _ := r.post(t, `{"model":"qwen","stream":true}`)
	if want := "data: {\"choices\":[{\"delta\":{\"content\":\"hi\"}}]}\n\ndata: [DONE]\n\n"; body != want {
		t.Errorf("stream was changed: %q", body)
	}
	_, body, _ = r.post(t, `{"model":"qwen","stream":true,"stream_options":{"include_usage":true}}`)
	if !strings.Contains(body, `"completion_tokens":11`) {
		t.Errorf("asked for counts, got %q", body)
	}
	r.post(t, `{"model":"qwen"}`)
	r.post(t, `{"model":"made-up"}`)
	u := r.usage(t)
	prompt, completion, requests, errs := 0, 0, 0, 0
	for _, x := range u.Totals {
		prompt, completion = prompt+x.PromptTokens, completion+x.CompletionTokens
		requests, errs = requests+x.Requests, errs+x.Errors
		if x.Model == "made-up" || x.Key != "default" {
			t.Errorf("total %+v", x)
		}
	}
	if prompt != 17 || completion != 27 || requests != 4 || errs != 1 || len(u.Recent) != 4 {
		t.Errorf("prompt %d completion %d requests %d errors %d recent %d", prompt, completion, requests, errs, len(u.Recent))
	}
}

const adaptersConfig = `models:
  qwen:  { type: chat, workers: [alpha, beta] }
  seer:  { type: chat, workers: [alpha] }
  gone:  { type: chat, workers: [] }
  embed: { type: embedding, workers: [alpha] }
`

func TestCombosAndVisionAdapter(t *testing.T) {
	r := newRigWith(t, adaptersConfig, "qwen", "seer")
	r.sync(t)
	save := func(body string) (int, string) { return r.api(t, "PUT", "/adapters", body) }
	for _, bad := range []string{
		`{"combos":[{"name":"qwen","models":["seer"],"strategy":"fallback"}]}`, // a model's name
		`{"combos":[{"name":"a","models":["embed"],"strategy":"fallback"}]}`,
		`{"combos":[{"name":"a","models":[],"strategy":"fallback"}]}`,
		`{"combos":[{"name":"a","models":["qwen"],"strategy":"random"}]}`,
		`{"vision":{"enabled":true,"models":["nothing"]}}`,
	} {
		if code, body := save(bad); code != 400 {
			t.Errorf("%s: %d %s", bad, code, body)
		}
	}
	if code, body := save(`{"combos":[{"name":"first","models":["gone","qwen","seer"],"strategy":"fallback"},` +
		`{"name":"turns","models":["qwen","seer"],"strategy":"round_robin"}],"vision":{"enabled":true,"models":["seer"]}}`); code != 204 {
		t.Fatalf("save: %d %s", code, body)
	}
	served := func(body string) string {
		t.Helper()
		code, reply, h := r.post(t, body)
		if code != 200 {
			t.Fatalf("%s: %d %s", body, code, reply)
		}
		return h.Get("X-Hive-Model")
	}
	if got := served(`{"model":"first"}`); got != "qwen" { // "gone" has no worker
		t.Errorf("fallback served %s", got)
	}
	if a, b := served(`{"model":"turns"}`), served(`{"model":"turns"}`); a == b {
		t.Errorf("round robin served %s twice", a)
	}
	_, list, _ := do(t, "GET", r.hub.URL+"/v1/models", r.client, "")
	if !strings.Contains(list, `"first"`) || !strings.Contains(list, `"turns"`) {
		t.Errorf("combos are not listed: %s", list)
	}
	image := `{"model":"qwen","messages":[{"role":"user","content":[{"type":"image_url","image_url":{"url":"data:,x"}}]}]}`
	if got := served(image); got != "seer" {
		t.Errorf("image request served by %s", got)
	}
	if got := served(`{"model":"qwen","messages":[{"role":"user","content":"text"}]}`); got != "qwen" {
		t.Errorf("text request served by %s", got)
	}
	save(`{"vision":{"enabled":false,"models":["seer"]}}`)
	if got := served(image); got != "qwen" {
		t.Errorf("adapter off, served by %s", got)
	}
}

func TestModelDetails(t *testing.T) {
	r := newRig(t)
	r.sync(t)
	for range 100 {
		_, body := r.api(t, "GET", "/overview", "")
		var o entity.Overview
		json.Unmarshal([]byte(body), &o)
		for _, m := range o.Models {
			if d := m.Details; m.Name == "qwen" && d != nil {
				if d.Family != "qwen3" || d.ParameterSize != "751M" || d.ContextLength != 40960 || d.Quantization != "Q4_K_M" {
					t.Errorf("details %+v", d)
				}
				return
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Error("details never arrived")
}

func TestSettings(t *testing.T) {
	r := newAdminRig(t)
	r.want(403, "read_only_key", "GET", "/settings", r.viewer, "", "")
	r.want(400, "invalid_settings", "PUT", "/settings", r.admin, "", `{"session_hours":0,"usage_days":30}`)
	r.want(204, "", "PUT", "/settings", r.admin, "", `{"session_hours":1,"usage_days":7,"count_stream_tokens":false}`)
	if got := r.want(200, "", "GET", "/settings", r.admin, "", ""); !strings.Contains(got, `"usage_days":7`) {
		t.Errorf("settings: %s", got)
	}
	_, token := login(t, r.url, r.admin)
	r.clock = r.clock.Add(2 * time.Hour)
	if code, _, _ := browser(t, r.url, "GET", "/keys", token, "", true); code != 401 {
		t.Errorf("session outlived its hour: %d", code)
	}
	r.want(204, "", "DELETE", "/usage", r.admin, "", "")
}
