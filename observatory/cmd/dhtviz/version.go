package main

import (
	"fmt"
	"runtime"
	"runtime/debug"
)

// versionString identifies this build for `-version` and the startup log:
// the VCS revision the binary was built from (with -dirty when the tree had
// uncommitted changes), the commit time, and the Go toolchain. Go stamps
// these into binaries built from a repository checkout, which is how
// scripts/build.sh and deploy/deploy.sh build; a build with no VCS stamp
// reports "devel".
func versionString() string {
	return fmt.Sprintf("%s (go %s)", buildVersion(), runtime.Version())
}

func buildVersion() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return "unknown"
	}
	return vcsStamp(info.Settings)
}

func vcsStamp(settings []debug.BuildSetting) string {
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
		return "devel"
	}
	if len(rev) > 12 {
		rev = rev[:12]
	}
	if dirty {
		rev += "-dirty"
	}
	if at != "" {
		rev += " " + at
	}
	return rev
}
