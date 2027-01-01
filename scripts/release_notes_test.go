package scripts_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestReleaseNotesOnlyWhenFinal(t *testing.T) {
	t.Parallel()
	const older = "\n## v1.2.0 - 2026-12-01\n\nOld.\n"
	for name, c := range map[string]struct{ changelog, want string }{
		"final": {"# Changelog\n\n## v1.3.0 - 2027-01-02\n\nNew.\n\n- One\n" + older, "New.\n\n- One\n"},
		"wrapped": {"## v1.3.0 - 2027-01-02\n\nOne\ntwo.\n\n- Three\n  four\n- Five\n\nRun:\n\n```bash\ngit pull\n  ./hive\n```\n\nSix.\n" + older,
			"One two.\n\n- Three four\n- Five\n\nRun:\n\n```bash\ngit pull\n  ./hive\n```\n\nSix.\n"},
		"not released": {"## v1.3.0 (not released yet)\n\nNew.\n" + older, ""},
		"missing":      {"## v1.30.0 - 2027-01-02\n\nNew.\n" + older, ""},
	} {
		file := filepath.Join(t.TempDir(), "CHANGELOG.md")
		os.WriteFile(file, []byte(c.changelog), 0o600)
		out, err := exec.Command("bash", "release_notes.sh", "v1.3.0", file).Output()
		if string(out) != c.want || (err == nil) != (c.want != "") {
			t.Errorf("%s: %v: %q", name, err, out)
		}
	}
}
