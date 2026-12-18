package sqlite

import (
	"os"
	"os/exec"
	"testing"
)

// TestBuildsWithoutCgo builds this package for other systems with cgo off,
// as the program is built for its six targets. It runs the go command, so it
// is skipped with -short.
func TestBuildsWithoutCgo(t *testing.T) {
	if testing.Short() {
		t.Skip("builds for other systems; skipped with -short")
	}
	goTool, err := exec.LookPath("go")
	if err != nil {
		t.Skip("no go command on PATH: " + err.Error())
	}
	for _, target := range [][2]string{{"linux", "arm64"}, {"darwin", "arm64"}, {"linux", "amd64"}, {"windows", "arm64"}} {
		t.Run(target[0]+"/"+target[1], func(t *testing.T) {
			t.Parallel()
			build := exec.Command(goTool, "build", ".")
			build.Env = append(os.Environ(), "GOOS="+target[0], "GOARCH="+target[1], "CGO_ENABLED=0")
			if out, err := build.CombinedOutput(); err != nil {
				t.Fatalf("go build: %v\n%s", err, out)
			}
		})
	}
}
