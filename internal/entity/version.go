package entity

import (
	"regexp"
	"runtime/debug"
	"strings"
)

// linked is the release tag or `git describe` text that the Dockerfile links in
// from its HIVE_VERSION argument. Nothing else sets it.
var linked string

// Version is this program's, hub and worker alike, without the tag's leading v:
// "1.3.0" only for a build of that tag, else such as "1.3.0-5-gabc1234" or "dev".
var Version = func() string {
	info, _ := debug.ReadBuildInfo()
	return versionOf(linked, info)
}()

var releaseTag = regexp.MustCompile(`^v\d+\.\d+\.\d+$`)

// versionOf falls back on what Go itself notes: `go build` in a clone notes the
// commit, and its tag if it has one. For any other commit Go makes up the next
// version number, which would read like a release, so that one is not used.
func versionOf(linked string, info *debug.BuildInfo) string {
	if v := strings.TrimPrefix(linked, "v"); v != "" {
		return v
	}
	if info == nil {
		return "dev"
	}
	if releaseTag.MatchString(info.Main.Version) {
		return info.Main.Version[1:]
	}
	commit, modified := "", ""
	for _, s := range info.Settings {
		switch {
		case s.Key == "vcs.revision":
			commit = "-" + s.Value[:min(7, len(s.Value))]
		case s.Key == "vcs.modified" && s.Value == "true":
			modified = "-modified"
		}
	}
	return "dev" + commit + modified
}
