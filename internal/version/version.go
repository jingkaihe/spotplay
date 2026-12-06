// Package version describes the running spotplay build.
//
// Release builds set Version, GitCommit and BuildTime with the linker, for
// example -ldflags "-X spotplay/internal/version.Version=1.2.3". Builds made
// with plain go build or go install fall back to the module version and Git
// revision that the Go toolchain embeds.
package version

import (
	"fmt"
	"runtime"
	"runtime/debug"
	"strings"
)

// Release builds override these defaults at link time.
var (
	Version   = "dev"
	GitCommit = "unknown"
	BuildTime = "unknown"
)

// Info describes a spotplay build.
type Info struct {
	Version   string
	GitCommit string
	BuildTime string
	GoVersion string
	Platform  string
}

// Get returns the linker-provided details, completed from embedded build
// information where the linker did not set them.
func Get() Info {
	info := Info{
		Version:   Version,
		GitCommit: GitCommit,
		BuildTime: BuildTime,
		GoVersion: runtime.Version(),
		Platform:  runtime.GOOS + "/" + runtime.GOARCH,
	}
	if build, ok := debug.ReadBuildInfo(); ok {
		info = withBuildInfo(info, build)
	}
	return info
}

func withBuildInfo(info Info, build *debug.BuildInfo) Info {
	// Go reports "(devel)" when it has no module version, such as in tests.
	if info.Version == "dev" && build.Main.Version != "" && build.Main.Version != "(devel)" {
		info.Version = strings.TrimPrefix(build.Main.Version, "v")
	}
	if info.GitCommit != "unknown" {
		return info
	}
	var revision string
	var modified bool
	for _, setting := range build.Settings {
		switch setting.Key {
		case "vcs.revision":
			revision = setting.Value
		case "vcs.modified":
			modified = setting.Value == "true"
		}
	}
	if revision == "" {
		return info
	}
	info.GitCommit = revision[:min(len(revision), 7)]
	if modified {
		info.GitCommit += "-dirty"
	}
	return info
}

// String formats the build on one line, omitting an unknown build time.
func (i Info) String() string {
	details := []string{"commit " + i.GitCommit}
	if i.BuildTime != "unknown" {
		details = append(details, "built "+i.BuildTime)
	}
	details = append(details, i.GoVersion+" "+i.Platform)
	return fmt.Sprintf("spotplay %s (%s)", i.Version, strings.Join(details, ", "))
}
