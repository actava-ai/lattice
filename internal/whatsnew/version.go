package whatsnew

import (
	"runtime/debug"
	"strings"
	"time"
)

// Tag is the release tag main was linked with (-X main.version) or its
// module version; main sets it at start. A release or overlay build has no VCS
// info (-trimpath, a git archive tree), so without it Version said only
// "lattice (unknown build)".
var Tag string

// Version is "lattice <tag> (<rev> · built <time>)", "lattice <tag>" when the
// build has no VCS info, or BuildInfo when there is no tag.
func Version() string { return WithTag(Tag, BuildInfo()) }

// WithTag labels build (a BuildInfo string) with tag.
func WithTag(tag, build string) string {
	if tag == "" {
		return build
	}
	rest := strings.TrimPrefix(build, "lattice ")
	if rest == "(unknown build)" {
		return "lattice " + tag
	}
	return "lattice " + tag + " (" + rest + ")"
}

// BuildInfo is "lattice <rev>[+dirty] · built YYYY-MM-DD HH:MM" from the build
// info, or "lattice (unknown build)".
func BuildInfo() string {
	bi, ok := debug.ReadBuildInfo()
	if !ok {
		return versionOf(nil)
	}
	return versionOf(bi.Settings)
}

func versionOf(settings []debug.BuildSetting) string {
	var rev, at string
	dirty := false
	for _, s := range settings {
		switch s.Key {
		case "vcs.revision":
			rev = s.Value
		case "vcs.time":
			at = s.Value
		case "vcs.modified":
			dirty = s.Value == "true"
		}
	}
	if rev == "" {
		return "lattice (unknown build)"
	}
	v := "lattice " + rev[:min(7, len(rev))]
	if dirty {
		v += "+dirty"
	}
	if t, err := time.Parse(time.RFC3339, at); err == nil {
		v += " · built " + t.Local().Format("2006-01-02 15:04")
	}
	return v
}
