package server

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/william-dwe/hivellama/internal/entity"
	"github.com/william-dwe/hivellama/internal/repository"
)

var rewrites time.Duration

// rewrite replaces a file and moves its time on, however coarse the clock.
func rewrite(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	rewrites += time.Second
	at := time.Now().Add(rewrites)
	if err := os.Chtimes(path, at, at); err != nil {
		t.Fatal(err)
	}
}

func modelNames(r repository.ConfigRepository) string {
	var out []string
	for _, m := range r.Models() {
		out = append(out, m.Name)
	}
	return strings.Join(out, " ")
}

func TestModelListFollowsHiveYAMLOnlyWhenItChanges(t *testing.T) {
	const first = "models:\n  a: { type: chat, workers: [alpha, beta] }\n"
	dir := t.TempDir()
	seed, path := filepath.Join(dir, "hive.yaml"), filepath.Join(dir, "data", "models.yaml")
	open := func() *repository.ConfigRepositoryImpl {
		t.Helper()
		r, err := repository.NewConfigRepository(path, seed)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	want := func(r repository.ConfigRepository, names string, differs bool) {
		t.Helper()
		if got := modelNames(r); got != names || r.DiffersFromSeed(r.Models()) != differs {
			t.Errorf("models %q differs %v, want %q %v", got, r.DiffersFromSeed(r.Models()), names, differs)
		}
	}
	bak := func() string {
		b, _ := os.ReadFile(path + ".bak")
		return string(b)
	}
	add := func(r repository.ConfigRepository, name string) {
		t.Helper()
		if _, err := r.Update(func(m []entity.Model) ([]entity.Model, error) {
			return append(m, entity.Model{Name: name, Type: entity.TypeChat}), nil
		}); err != nil {
			t.Fatal(err)
		}
	}

	rewrite(t, seed, first)
	r := open()
	want(r, "a", false)
	add(r, "b")
	want(r, "a b", true)
	want(open(), "a b", true) // survives a restart

	// Comments, layout and order are not a change.
	rewrite(t, seed, "# note\nmodels:\n  a:\n    workers: [beta, alpha]\n    type: chat\n")
	want(r, "a b", true)
	want(open(), "a b", true)
	if bak() != "" {
		t.Error("backed up without replacing")
	}

	// A broken, empty or missing file replaces nothing.
	for _, bad := range []string{"models: [", "", "# cut off\n", "models:\n  a: { type: nope }\n"} {
		rewrite(t, seed, bad)
		want(r, "a b", true)
		want(open(), "a b", true)
	}
	if err := os.Remove(seed); err != nil {
		t.Fatal(err)
	}
	want(open(), "a b", true)

	// A real change replaces everything, keeping the old list.
	rewrite(t, seed, "models:\n  c: { type: chat }\n")
	want(r, "c", false)
	if !strings.Contains(bak(), "b:") {
		t.Errorf("backup: %q", bak())
	}
	// Going back is a change too, also while the hub is down.
	add(r, "d")
	rewrite(t, seed, first)
	want(open(), "a", false)

	// Committing what the dashboard did replaces nothing.
	r = open()
	add(r, "e")
	before := bak()
	rewrite(t, seed, first+"  e: { type: chat }\n")
	want(r, "a e", false)
	if bak() != before {
		t.Error("backed up an identical list")
	}

	// An empty list written as such is a real change.
	rewrite(t, seed, "models: {}\n")
	want(r, "", false)

	// Hand edits to the hub's file are read, and a broken one is not written over.
	rewrite(t, path, "models:\n  hand: { type: chat }\n")
	want(r, "hand", true)
	rewrite(t, path, "models: [")
	if _, err := r.Update(func(m []entity.Model) ([]entity.Model, error) { return nil, nil }); err == nil {
		t.Error("overwrote a broken hand edit")
	}
	want(r, "hand", true)
}

// RunHub keeps its list beside the keys, and needs one to start.
func TestHubStartsFromHiveYAML(t *testing.T) {
	for _, content := range []string{config, ""} {
		dir := t.TempDir()
		seed := filepath.Join(dir, "hive.yaml")
		rewrite(t, seed, content)
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		addr := l.Addr().String()
		l.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		err = RunHub(ctx, HubOptions{ConfigPath: seed, KeysPath: filepath.Join(dir, "data", "keys.json"),
			Listen: addr, InContainer: true})
		cancel()
		if (err != nil) != (content == "") {
			t.Errorf("%q: %v", content, err)
		}
		entries, _ := os.ReadDir(filepath.Join(dir, "data"))
		var names []string
		for _, e := range entries {
			names = append(names, e.Name())
		}
		if content != "" && !slices.Equal(names, []string{"hive.yaml.applied", "keys.json", "models.yaml"}) {
			t.Errorf("data: %v", names)
		}
	}
}
