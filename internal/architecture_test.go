package internal_test

import (
	"go/parser"
	"go/token"
	"path/filepath"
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
				if ok && !slices.Contains(may, dep) {
					t.Errorf("%s must not import %s", file, dep)
				}
			}
		}
	}
}
