package entity

import (
	"runtime/debug"
	"testing"
)

func TestVersionComesFromTheTag(t *testing.T) {
	const commit = "abc1234def5678900000000000000000000000ff"
	for name, c := range map[string]struct {
		linked, module, commit string
		modified               bool
		want                   string
	}{
		"Docker, from a tag":             {linked: "v1.3.0", want: "1.3.0"},
		"Docker, tag without the v":      {linked: "1.3.0", want: "1.3.0"},
		"Docker, after a tag":            {linked: "v1.3.0-5-gabc1234", want: "1.3.0-5-gabc1234"},
		"Docker, changed files":          {linked: "v1.3.0-modified", want: "1.3.0-modified"},
		"Docker, no tag":                 {linked: "dev-abc1234", want: "dev-abc1234"},
		"Docker, not told":               {module: "(devel)", want: "dev"},
		"the build argument goes first":  {linked: "v1.3.0", module: "v1.2.0", commit: commit, want: "1.3.0"},
		"go build, from a tag":           {module: "v1.3.0", commit: commit, want: "1.3.0"},
		"go install, from a tag":         {module: "v1.3.0", want: "1.3.0"},
		"go build, after a tag":          {module: "v1.3.1-0.20270101012018-abc1234def56", commit: commit, want: "dev-abc1234"},
		"go build, no tag":               {module: "v0.0.0-20270101012018-abc1234def56", commit: commit, want: "dev-abc1234"},
		"go build, changed since a tag":  {module: "v1.3.0+dirty", commit: commit, modified: true, want: "dev-abc1234-modified"},
		"go install, not a tag":          {module: "v1.3.1-0.20270101012018-abc1234def56", want: "dev"},
		"go build, without git":          {module: "(devel)", want: "dev"},
		"go test, which notes no commit": {want: "dev"},
	} {
		t.Run(name, func(t *testing.T) {
			info := &debug.BuildInfo{Main: debug.Module{Version: c.module}}
			if c.commit != "" {
				info.Settings = append(info.Settings, debug.BuildSetting{Key: "vcs.revision", Value: c.commit})
			}
			if c.modified {
				info.Settings = append(info.Settings, debug.BuildSetting{Key: "vcs.modified", Value: "true"})
			}
			if got := versionOf(c.linked, info); got != c.want {
				t.Errorf("got %q, want %q", got, c.want)
			}
		})
	}
	if got := versionOf("", nil); got != "dev" {
		t.Errorf("no build information: %q", got)
	}
}
