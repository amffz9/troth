package main

import (
	"runtime/debug"

	"troth/internal/platform"
	"troth/internal/shell"
)

// programInfo is what the window shows about the program. The commit and its
// time are the ones that `go build` records by itself in a git checkout, so no
// build flag has to carry them; they are empty in a build from anything else.
func programInfo(isDemo bool) shell.Info {
	info := shell.Info{Platform: platform.Current(), Demo: isDemo, Version: version}
	build, ok := debug.ReadBuildInfo()
	if !ok {
		return info
	}
	info.GoVersion = build.GoVersion
	for _, setting := range build.Settings {
		switch setting.Key {
		case "vcs.revision":
			info.Commit = setting.Value
		case "vcs.time":
			info.CommitTime = setting.Value
		case "vcs.modified":
			info.Modified = setting.Value == "true"
		}
	}
	return info
}
