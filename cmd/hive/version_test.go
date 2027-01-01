package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// command runs in an empty folder, with no settings and no home folder.
func command(t *testing.T, bin string, args ...string) string {
	t.Helper()
	cmd := exec.Command(bin, args...)
	cmd.Dir, cmd.Env = t.TempDir(), []string{}
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("%v: %v\n%s", args, err, stderr.String())
	}
	if left, err := os.ReadDir(cmd.Dir); err != nil || len(left) > 0 {
		t.Errorf("left behind: %v %v", left, err)
	}
	return stdout.String()
}

// As the Dockerfile builds it: the flag is read from there, so that a renamed
// variable cannot quietly turn every image into "dev".
func TestVersionIsTheBuildArgument(t *testing.T) {
	dockerfile, err := os.ReadFile("../../Dockerfile")
	if err != nil {
		t.Fatal(err)
	}
	_, rest, _ := strings.Cut(string(dockerfile), `-ldflags="`)
	flags, _, ok := strings.Cut(rest, `"`)
	if !ok || strings.Count(string(dockerfile), `-ldflags="`+flags+`"`) != strings.Count(string(dockerfile), "go build") {
		t.Fatalf("the builds in the Dockerfile do not share one -ldflags: %q", flags)
	}
	for given, want := range map[string]string{"v1.3.0": "1.3.0\n", "": "dev\n"} {
		bin := filepath.Join(t.TempDir(), "hive")
		build := exec.Command("go", "build", "-buildvcs=false", "-ldflags="+strings.ReplaceAll(flags, "$HIVE_VERSION", given), "-o", bin, ".")
		if out, err := build.CombinedOutput(); err != nil {
			t.Fatalf("build: %v\n%s", err, out)
		}
		if got := command(t, bin, "version"); got != want {
			t.Errorf("HIVE_VERSION=%q: got %q, want %q", given, got, want)
		}
	}
}
