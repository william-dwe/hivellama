package scripts_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// What ./hive gives the Docker build, as a clone goes from no tag to past one.
func TestSourceVersion(t *testing.T) {
	t.Parallel()
	script, err := filepath.Abs("source_version.sh")
	if err != nil {
		t.Fatal(err)
	}
	outer := t.TempDir()
	dir := filepath.Join(outer, "clone")
	run := func(in, name string, args ...string) string {
		t.Helper()
		cmd := exec.Command(name, args...)
		cmd.Dir = in
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null",
			"GIT_AUTHOR_NAME=a", "GIT_AUTHOR_EMAIL=a@example.com", "GIT_COMMITTER_NAME=a", "GIT_COMMITTER_EMAIL=a@example.com")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%s %v: %v\n%s", name, args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	want := func(in, pattern string) {
		t.Helper()
		if got := run(in, "bash", "-c", `set -euo pipefail; . "$1"; v=$(source_version); echo "$v"`, "hive", script); !regexp.MustCompile("^" + pattern + "$").MatchString(got) {
			t.Errorf("got %q, want %s", got, pattern)
		}
	}
	commit := func() { run(dir, "git", "commit", "-q", "--allow-empty", "-m", "x") }

	run(outer, "git", "init", "-q", "clone")
	want(dir, `dev`) // no commit yet
	os.WriteFile(filepath.Join(dir, "file"), []byte("1"), 0o600)
	run(dir, "git", "add", ".")
	commit()
	want(dir, `dev-[0-9a-f]{7,}`)
	run(dir, "git", "tag", "not-a-version")
	want(dir, `dev-[0-9a-f]{7,}`)
	run(dir, "git", "tag", "v1.3.0")
	want(dir, `v1\.3\.0`)
	os.WriteFile(filepath.Join(dir, "file"), []byte("2"), 0o600)
	want(dir, `v1\.3\.0-modified`)
	run(dir, "git", "checkout", "-q", "file")

	// Docker copies a new file into the build too, whatever git is set to show.
	extra := filepath.Join(dir, "extra.go")
	os.WriteFile(extra, nil, 0o600)
	want(dir, `v1\.3\.0-modified`)
	run(dir, "git", "config", "status.showUntrackedFiles", "no")
	want(dir, `v1\.3\.0-modified`)
	os.WriteFile(filepath.Join(dir, ".git", "info", "exclude"), []byte("extra.go\n"), 0o600)
	want(dir, `v1\.3\.0`) // ignored, as the settings and keys of a clone are
	os.Remove(extra)
	commit()
	want(dir, `v1\.3\.0-1-g[0-9a-f]{7,}`)

	// An unpacked download inside some other repository.
	inside := filepath.Join(dir, "download")
	os.Mkdir(inside, 0o700)
	want(inside, `dev`)
}
