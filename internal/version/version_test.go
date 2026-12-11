package version

import (
	"runtime/debug"
	"testing"
)

func TestFromBuildInfo(t *testing.T) {
	tests := []struct {
		name string
		bi   debug.BuildInfo
		want Info
	}{
		{
			name: "tagged release",
			bi: debug.BuildInfo{
				GoVersion: "go1.27.5",
				Main:      debug.Module{Version: "v0.1.0"},
				Settings: []debug.BuildSetting{
					{Key: "vcs.revision", Value: "1a2b3c4d5e6f7a8b9c0d1e2f3a4b5c6d7e8f9a0b"},
					{Key: "vcs.time", Value: "2026-12-11T10:00:00Z"},
					{Key: "vcs.modified", Value: "false"},
				},
			},
			want: Info{
				Version:   "v0.1.0",
				Revision:  "1a2b3c4d5e6f7a8b9c0d1e2f3a4b5c6d7e8f9a0b",
				Time:      "2026-12-11T10:00:00Z",
				GoVersion: "go1.27.5",
			},
		},
		{
			name: "local build with uncommitted changes",
			bi: debug.BuildInfo{
				GoVersion: "go1.27.5",
				Main:      debug.Module{Version: "v0.0.0-20261211100000-1a2b3c4d5e6f+dirty"},
				Settings: []debug.BuildSetting{
					{Key: "vcs.revision", Value: "1a2b3c4d5e6f7a8b9c0d1e2f3a4b5c6d7e8f9a0b"},
					{Key: "vcs.modified", Value: "true"},
				},
			},
			want: Info{
				Version:   "v0.0.0-20261211100000-1a2b3c4d5e6f+dirty",
				Revision:  "1a2b3c4d5e6f7a8b9c0d1e2f3a4b5c6d7e8f9a0b",
				Modified:  true,
				GoVersion: "go1.27.5",
			},
		},
		{
			name: "built outside version control",
			bi:   debug.BuildInfo{GoVersion: "go1.27.5", Main: debug.Module{Version: "(devel)"}},
			want: Info{Version: "devel", GoVersion: "go1.27.5"},
		},
		{
			name: "no main module version",
			bi:   debug.BuildInfo{},
			want: Info{Version: "devel"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := fromBuildInfo(&tt.bi); got != tt.want {
				t.Errorf("fromBuildInfo() = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestInfoString(t *testing.T) {
	tests := []struct {
		name string
		info Info
		want string
	}{
		{
			name: "full",
			info: Info{
				Version:   "v0.1.0",
				Revision:  "1a2b3c4d5e6f7a8b9c0d1e2f3a4b5c6d7e8f9a0b",
				Time:      "2026-12-11T10:00:00Z",
				GoVersion: "go1.27.5",
			},
			want: "v0.1.0 (rev 1a2b3c4d5e6f, 2026-12-11T10:00:00Z, go1.27.5)",
		},
		{
			name: "modified tree",
			info: Info{Version: "devel", Revision: "1a2b3c4d5e6f7a8b", Modified: true},
			want: "devel (rev 1a2b3c4d5e6f-dirty)",
		},
		{
			name: "short revision is kept whole",
			info: Info{Version: "devel", Revision: "abc123"},
			want: "devel (rev abc123)",
		},
		{
			name: "version only",
			info: Info{Version: "unknown"},
			want: "unknown",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.info.String(); got != tt.want {
				t.Errorf("String() = %q, want %q", got, tt.want)
			}
		})
	}
}
