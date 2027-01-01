package internal_test

import (
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func TestLayersImportOnlyWhatTheyMay(t *testing.T) {
	allowed := map[string][]string{
		"entity":                     {},
		"errorlist":                  {},
		"middleware":                 {},
		"repository":                 {"entity", "errorlist"},
		"repository/file_repository": {"entity", "errorlist", "repository"},
		"usecase":                    {"entity", "errorlist", "repository", "repository/file_repository"},
		"handler":                    {"entity", "errorlist", "usecase"},
	}
	for layer, may := range allowed {
		files, err := filepath.Glob(layer + "/*.go")
		if err != nil || len(files) == 0 {
			t.Fatalf("no files in %s", layer)
		}
		for _, file := range files {
			f, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.ImportsOnly)
			if err != nil {
				t.Fatal(err)
			}
			for _, imp := range f.Imports {
				_, dep, ok := strings.Cut(strings.Trim(imp.Path.Value, `"`), "hivellama/internal/")
				if dep == "dnstest" && strings.HasSuffix(file, "_test.go") {
					continue // a helper for tests only
				}
				if ok && !slices.Contains(may, dep) {
					t.Errorf("%s must not import %s", file, dep)
				}
			}
		}
	}
}

// The dashboard points one way: app uses features, features use shared. A feature
// does not use another.
func TestDashboardImportsOneWay(t *testing.T) {
	relative := regexp.MustCompile(`(?m)^(?:import|export)\s[^\n]*?['"](\.[^'"]*)['"]`)
	// area is "shared", "app" or "features/<name>".
	area := func(p string) string {
		parts := strings.Split(p, "/")
		if parts[0] == "features" && len(parts) > 2 {
			return parts[0] + "/" + parts[1]
		}
		return parts[0]
	}
	src := os.DirFS("../web/src")
	err := fs.WalkDir(src, ".", func(file string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		from := area(file)
		if from != "main.tsx" && from != "app" && from != "shared" && !strings.HasPrefix(from, "features/") {
			t.Errorf("%s belongs in app, features/<name> or shared", file)
		}
		b, err := fs.ReadFile(src, file)
		if err != nil {
			return err
		}
		for _, m := range relative.FindAllStringSubmatch(string(b), -1) {
			to := area(path.Join(path.Dir(file), m[1]))
			if from != "main.tsx" && from != "app" && to != from && to != "shared" {
				t.Errorf("%s must not import %s", file, m[1])
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
