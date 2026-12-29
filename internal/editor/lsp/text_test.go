package lsp

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"troth/internal/api"
	"troth/internal/editor/scope"
	m "troth/internal/model"
)

// Positions in every encoding, across CRLF, a lone CR, an emoji (two UTF-16
// units, one UTF-32 unit, four bytes) and a two-byte letter.
func TestPositions(t *testing.T) {
	text := "a\r\nb😀c\rdé\nx"
	// byte offsets: a=0 \r=1 \n=2 b=3 😀=4..7 c=8 \r=9 d=10 é=11..12 \n=13 x=14
	tests := []struct {
		offset int
		enc    Encoding
		pos    Position
	}{
		{0, UTF16, Position{0, 0}},
		{1, UTF16, Position{0, 1}},
		{3, UTF16, Position{1, 0}},
		{8, UTF16, Position{1, 3}},
		{8, UTF8, Position{1, 5}},
		{8, UTF32, Position{1, 2}},
		{9, UTF16, Position{1, 4}},
		{10, UTF16, Position{2, 0}},
		{13, UTF16, Position{2, 2}},
		{13, UTF8, Position{2, 3}},
		{14, UTF16, Position{3, 0}},
		{15, UTF16, Position{3, 1}},
	}
	for _, tc := range tests {
		if got := PositionAt(text, tc.offset, tc.enc); got != tc.pos {
			t.Errorf("PositionAt(%d, %s) = %+v, want %+v", tc.offset, tc.enc, got, tc.pos)
		}
		if got := Offset(text, tc.pos, tc.enc); got != tc.offset {
			t.Errorf("Offset(%+v, %s) = %d, want %d", tc.pos, tc.enc, got, tc.offset)
		}
	}
	// Between \r and \n is the end of the line; past the end of a line too.
	if got := PositionAt(text, 2, UTF16); got != (Position{0, 1}) {
		t.Errorf("inside CRLF: %+v", got)
	}
	if got := Offset(text, Position{0, 99}, UTF16); got != 1 {
		t.Errorf("past the line end: %d", got)
	}
	// Half of a surrogate pair means the start of the character.
	if got := Offset(text, Position{1, 2}, UTF16); got != 4 {
		t.Errorf("inside the emoji: %d", got)
	}
	if got := Offset(text, Position{9, 0}, UTF16); got != len(text) {
		t.Errorf("past the last line: %d", got)
	}
	if ChooseEncoding([]string{"utf-32", "utf-8"}) != UTF32 || ChooseEncoding(nil) != UTF16 || ChooseEncoding([]string{"latin1"}) != UTF16 {
		t.Error("encoding choice")
	}

	// An incremental change after the emoji, in UTF-16 units.
	changed, err := ApplyChange(text, ContentChange{Range: &Range{Start: Position{1, 3}, End: Position{1, 4}}, Text: "Z"}, UTF16)
	if err != nil || changed != "a\r\nb😀Z\rdé\nx" {
		t.Errorf("change: %q %v", changed, err)
	}
}

func TestPlaceOf(t *testing.T) {
	ubuntu := Origin{WSL: true, Distribution: "Ubuntu"}
	tests := []struct {
		uri    string
		origin Origin
		drive  bool
		want   string // canonical root, or "!" for a problem
	}{
		{"file:///c%3A/work/shop", Origin{}, true, "local:c:/work/shop"},
		{"file:///C:/work/shop/", Origin{}, true, "local:c:/work/shop"},
		{"file://wsl.localhost/Ubuntu/home/me/app", Origin{}, true, "wsl://Ubuntu/home/me/app"},
		{"file://wsl%24/Debian/home/me/app", Origin{}, true, "wsl://Debian/home/me/app"},
		{"file:///home/me/app", ubuntu, true, "wsl://Ubuntu/home/me/app"},
		{"file:///home/me/app", Origin{WSL: true}, true, "!"},
		{"file:///home/me/app", Origin{}, true, "!"},
		{"file://server/share/x", Origin{}, true, "!"},
		{"untitled:Untitled-1", Origin{}, true, "!"},
		{"file:///home/me/app", Origin{}, false, "local:/home/me/app"},
		{"file:///home/me/../me/app", Origin{}, false, "local:/home/me/app"},
		{"file:///c:/work", Origin{}, false, "!"},
		{"file://wsl.localhost/Ubuntu/x", Origin{}, false, "!"},
	}
	for _, tc := range tests {
		id, why := placeOf(tc.uri, tc.origin, tc.drive)
		got := id.String()
		if why != "" {
			got = "!"
		}
		if got != tc.want {
			t.Errorf("placeOf(%q, %+v, %v) = %q (%s), want %q", tc.uri, tc.origin, tc.drive, got, why, tc.want)
		}
	}
	root, _ := placeOf("file:///c%3A/Work/Shop", Origin{}, true)
	doc, _ := placeOf("file:///c%3A/work/shop/src/A.php", Origin{}, true)
	if rel, ok := within(root, doc); !ok || rel != "src/A.php" {
		t.Errorf("within on a drive: %q %v", rel, ok)
	}
	if label := rootLabel(root); label != `C:\Work\Shop` {
		t.Errorf("label %q", label)
	}
	wslRoot, _ := placeOf("file:///home/me/app", ubuntu, true)
	other, _ := placeOf("file:///home/me/app/x.sql", Origin{WSL: true, Distribution: "Debian"}, true)
	if _, ok := within(wslRoot, other); ok {
		t.Error("a file of another distribution counted as inside the root")
	}
	if label := rootLabel(wslRoot); label != `\\wsl.localhost\Ubuntu\home\me\app` {
		t.Errorf("label %q", label)
	}
}

// The grants file: written atomically, read back the same, and refused when
// its version is unknown or its rules do not match their fingerprint.
func TestGrantsFile(t *testing.T) {
	dir := t.TempDir()
	rules, err := scope.Parse([]byte("[[rule]]\npath = \"src/**\"\ntarget = \"billing\"\n"))
	if err != nil {
		t.Fatal(err)
	}
	id, _ := scope.ParseRootIdentity("wsl://Ubuntu/home/me/app")
	g := &grant{root: id.String(), id: id, client: "PhpStorm", target: billing,
		aliases:   map[string]api.EditorTarget{"billing": {Profile: "p1", Database: "b1", Also: []m.DatabaseID{"a1"}}},
		overrides: map[string]api.EditorTarget{"src/x.php": billing}, rules: rules, print: scope.Fingerprint(rules)}
	if err := saveGrants(dir, map[string]*grant{g.root: g}); err != nil {
		t.Fatal(err)
	}
	loaded, err := loadGrants(dir)
	if err != nil {
		t.Fatal(err)
	}
	back := loaded[g.root]
	if back == nil || back.print != g.print || back.aliases["billing"].Also[0] != "a1" || back.overrides["src/x.php"].Database != "b1" {
		t.Fatalf("read back: %+v", back)
	}
	path := filepath.Join(dir, grantsFile)
	data, _ := os.ReadFile(path)
	for name, bad := range map[string]string{
		"newer version":  strings.Replace(string(data), `"version": 1`, `"version": 3`, 1),
		"part of two":    strings.Replace(string(data), `"overrides"`, `"folders": {"src": {"profile": "p1", "database": "b1", "also": []}}, "overrides"`, 1),
		"changed rules":  strings.Replace(string(data), `"src/**"`, `"lib/**"`, 1),
		"unknown field":  strings.Replace(string(data), `"version": 1`, `"version": 1, "x": 1`, 1),
		"trailing data":  string(data) + "{}",
		"not canonical":  strings.Replace(string(data), "wsl://Ubuntu/home/me/app", "wsl://Ubuntu/home/me/../me/app", 1),
		"override climb": strings.Replace(string(data), `"src/x.php"`, `"../x.php"`, 1),
	} {
		if err := os.WriteFile(path, []byte(bad), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := loadGrants(dir); err == nil {
			t.Errorf("%s: accepted", name)
		} else if strings.Contains(err.Error(), "src/") || strings.Contains(err.Error(), "lib/") {
			t.Errorf("%s: the error quotes the file: %v", name, err)
		}
	}
}
