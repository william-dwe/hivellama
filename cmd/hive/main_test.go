package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// The built program prints both files whole, from an empty folder, with no settings
// and no home folder, and leaves nothing behind.
func TestLicensesNeedsNothing(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "hive")
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	cmd := exec.Command(bin, "licenses")
	cmd.Dir, cmd.Env = t.TempDir(), []string{}
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("hive licenses: %v\n%s", err, stderr.String())
	}
	for _, name := range []string{"LICENSE", "THIRD_PARTY_NOTICES.md"} {
		want, err := os.ReadFile("../../" + name)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Contains(stdout.Bytes(), want) {
			t.Errorf("the output lacks %s", name)
		}
	}
	if left, err := os.ReadDir(cmd.Dir); err != nil || len(left) > 0 {
		t.Errorf("left behind: %v %v", left, err)
	}
}
