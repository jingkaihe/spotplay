package version

import (
	"runtime/debug"
	"testing"
)

func TestWithBuildInfo(t *testing.T) {
	stamped := &debug.BuildInfo{
		Main: debug.Module{Version: "v0.1.1-0.20261206120000-0123456789ab+dirty"},
		Settings: []debug.BuildSetting{
			{Key: "vcs.revision", Value: "0123456789abcdef"},
			{Key: "vcs.modified", Value: "true"},
		},
	}
	unstamped := &debug.BuildInfo{Main: debug.Module{Version: "(devel)"}}
	release := Info{Version: "1.2.3", GitCommit: "abc1234", BuildTime: "2026-12-06T10:00:00Z"}
	dev := Info{Version: "dev", GitCommit: "unknown", BuildTime: "unknown"}

	for _, tc := range []struct {
		name  string
		info  Info
		build *debug.BuildInfo
		want  Info
	}{
		{"release build keeps linker values", release, stamped, release},
		{
			"go build fills module version and commit",
			dev,
			stamped,
			Info{
				Version:   "0.1.1-0.20261206120000-0123456789ab+dirty",
				GitCommit: "0123456-dirty",
				BuildTime: "unknown",
			},
		},
		{"unstamped build keeps defaults", dev, unstamped, dev},
	} {
		if got := withBuildInfo(tc.info, tc.build); got != tc.want {
			t.Errorf("%s: got %+v, want %+v", tc.name, got, tc.want)
		}
	}
}

func TestInfoString(t *testing.T) {
	for _, tc := range []struct {
		info Info
		want string
	}{
		{
			Info{
				Version:   "1.2.3",
				GitCommit: "abc1234",
				BuildTime: "2026-12-06T10:00:00Z",
				GoVersion: "go1.27.3",
				Platform:  "darwin/arm64",
			},
			"spotplay 1.2.3 (commit abc1234, built 2026-12-06T10:00:00Z, go1.27.3 darwin/arm64)",
		},
		{
			Info{
				Version:   "dev",
				GitCommit: "unknown",
				BuildTime: "unknown",
				GoVersion: "go1.27.3",
				Platform:  "linux/amd64",
			},
			"spotplay dev (commit unknown, go1.27.3 linux/amd64)",
		},
	} {
		if got := tc.info.String(); got != tc.want {
			t.Errorf("got %q, want %q", got, tc.want)
		}
	}
}
