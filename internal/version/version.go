// Package version reports what a KageOS binary was built from.
//
// The Go toolchain stamps the module version and VCS details into every
// binary built inside the repository, so no linker flags are needed.
package version

import (
	"runtime/debug"
	"strings"
)

// Info describes a build.
type Info struct {
	Version   string
	Revision  string
	Time      string
	Modified  bool
	GoVersion string
}

// Get returns the build information of the running binary.
func Get() Info {
	bi, ok := debug.ReadBuildInfo()
	if !ok {
		return Info{Version: "unknown"}
	}
	return fromBuildInfo(bi)
}

func fromBuildInfo(bi *debug.BuildInfo) Info {
	info := Info{Version: bi.Main.Version, GoVersion: bi.GoVersion}
	if info.Version == "" || info.Version == "(devel)" {
		info.Version = "devel"
	}
	for _, s := range bi.Settings {
		switch s.Key {
		case "vcs.revision":
			info.Revision = s.Value
		case "vcs.time":
			info.Time = s.Value
		case "vcs.modified":
			info.Modified = s.Value == "true"
		}
	}
	return info
}

// String formats the build as a single line, for example
// "v0.1.0 (rev 1a2b3c4d5e6f, 2026-12-11T10:00:00Z, go1.27.5)".
func (i Info) String() string {
	var details []string
	if i.Revision != "" {
		rev := i.Revision[:min(len(i.Revision), 12)]
		if i.Modified {
			rev += "-dirty"
		}
		details = append(details, "rev "+rev)
	}
	if i.Time != "" {
		details = append(details, i.Time)
	}
	if i.GoVersion != "" {
		details = append(details, i.GoVersion)
	}
	if len(details) == 0 {
		return i.Version
	}
	return i.Version + " (" + strings.Join(details, ", ") + ")"
}
