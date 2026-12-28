package main

import (
	"encoding/json"
	"os"
	"regexp"
	"testing"
)

// The version is written in three places, and RELEASING.md says to change all.
// The check for a newer version compares it with the tags of the releases, so
// it also has to be three plain numbers.
func TestVersionIsWrittenTheSameEverywhere(t *testing.T) {
	if !regexp.MustCompile(`^\d+\.\d+\.\d+$`).MatchString(version) {
		t.Errorf("version %q is not MAJOR.MINOR.PATCH", version)
	}
	for _, name := range []string{"../../frontend/package.json", "../../frontend/package-lock.json"} {
		data, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		var file struct {
			Version string `json:"version"`
		}
		if err := json.Unmarshal(data, &file); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if file.Version != version {
			t.Errorf("%s says %q, cmd/troth/main.go says %q", name, file.Version, version)
		}
	}
	// troth-editor, which the editor plugins carry, says the same.
	helper, err := os.ReadFile("../troth-editor/main.go")
	if err != nil {
		t.Fatal(err)
	}
	written := regexp.MustCompile(`const version = "([^"]*)"`).FindSubmatch(helper)
	if written == nil || string(written[1]) != version {
		t.Errorf("cmd/troth-editor/main.go says %q, cmd/troth/main.go says %q", written, version)
	}
}
