package buildinfo

import "fmt"

// Values are overridden at build time via -ldflags "-X moshiro/internal/buildinfo.<Var>=...".
// BuildTime follows RFC 3339 in UTC (e.g. 2026-12-24T04:38:45Z).
var (
	Version   = "dev"
	Commit    = "dev"
	BuildTime = "unknown"
)

type Info struct {
	Version   string `json:"version"`
	Commit    string `json:"commit"`
	BuildTime string `json:"build_time"`
}

func ShortCommit() string {
	if len(Commit) > 7 {
		return Commit[:7]
	}
	return Commit
}

func Get() Info {
	return Info{
		Version:   Version,
		Commit:    ShortCommit(),
		BuildTime: BuildTime,
	}
}

func String() string {
	info := Get()
	return fmt.Sprintf("%s (%s, %s)", info.Version, info.Commit, info.BuildTime)
}
