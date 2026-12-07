package main

import (
	"runtime/debug"
	"strings"
	"testing"
)

func TestVCSStamp(t *testing.T) {
	set := func(kv ...string) []debug.BuildSetting {
		var out []debug.BuildSetting
		for i := 0; i+1 < len(kv); i += 2 {
			out = append(out, debug.BuildSetting{Key: kv[i], Value: kv[i+1]})
		}
		return out
	}
	cases := []struct {
		name string
		in   []debug.BuildSetting
		want string
	}{
		{"no settings", nil, "devel"},
		{"no revision", set("vcs.time", "2026-01-01T00:00:00Z"), "devel"},
		{"short revision kept", set("vcs.revision", "abc123"), "abc123"},
		{"long revision truncated, time appended",
			set("vcs.revision", "0123456789abcdef0123", "vcs.time", "2026-01-01T00:00:00Z"),
			"0123456789ab 2026-01-01T00:00:00Z"},
		{"dirty marked",
			set("vcs.revision", "0123456789abcdef", "vcs.modified", "true"),
			"0123456789ab-dirty"},
		{"clean not marked",
			set("vcs.revision", "0123456789abcdef", "vcs.modified", "false"),
			"0123456789ab"},
	}
	for _, c := range cases {
		if got := vcsStamp(c.in); got != c.want {
			t.Errorf("%s: vcsStamp = %q, want %q", c.name, got, c.want)
		}
	}
}

func TestVersionStringNonEmpty(t *testing.T) {
	// Test binaries carry no VCS stamp, so this only pins the shape.
	if s := versionString(); !strings.Contains(s, "(go go") {
		t.Errorf("versionString = %q, want build version plus Go version", s)
	}
}
