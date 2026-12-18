package query

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"troth/internal/sqltext"
)

// A SQLite session can reach other files: ATTACH opens one, VACUUM INTO
// writes one. A writable tab could so change a file that Troth holds
// read-only under another connection, past the gate of that connection. So
// ATTACH is refused for a file of a read-only connection, and for a file
// that is not named in quotes, which cannot be told; VACUUM INTO is refused
// for any file Troth knows.

func fileRefusals(target Target, text string) []sqltext.Finding {
	var findings []sqltext.Finding
	for _, statement := range sqltext.SQLite.Statements(text) {
		tokens := sqltext.Code(statement.Tokens)
		at := -1
		attach := statement.First == "ATTACH"
		switch {
		case attach:
			at = 1
			if at < len(tokens) && tokens[at].Is("DATABASE") {
				at++
			}
		case statement.First == "VACUUM":
			if into := statement.Find("INTO"); into >= 0 {
				at = into + 1
			}
		}
		if at < 0 {
			continue
		}
		first := statement.Tokens[0]
		if at >= len(tokens) || tokens[at].Kind != sqltext.String || at+1 < len(tokens) && !tokens[at+1].Is("AS") && !tokens[at+1].IsOp(";") {
			findings = append(findings, sqltext.Finding{Start: first.Start, End: first.End,
				Message: "Troth can only tell which file this is when it is named in quotes on its own, such as 'C:/data/other.db'."})
			continue
		}
		file, ok := knownFile(target.Files, tokens[at].Name)
		switch {
		case !ok:
		case attach && file.ReadOnly:
			findings = append(findings, sqltext.Finding{Start: tokens[at].Start, End: tokens[at].End,
				Message: fmt.Sprintf("%s is the file of a connection that is read-only in Troth, so it is not attached here.", file.Path)})
		case !attach:
			findings = append(findings, sqltext.Finding{Start: tokens[at].Start, End: tokens[at].End,
				Message: fmt.Sprintf("%s is the file of a connection in Troth, so VACUUM INTO does not write it.", file.Path)})
		}
	}
	return findings
}

// knownFile finds the file a name stands for, as SQLite would open it: a
// file: URI or a path, relative to the working folder.
func knownFile(files []KnownFile, name string) (KnownFile, bool) {
	path := name
	if strings.HasPrefix(strings.ToLower(name), "file:") {
		if parsed, err := url.Parse(name); err == nil {
			path = parsed.Path
			if path == "" {
				path = parsed.Opaque
			}
			if len(path) > 2 && path[0] == '/' && path[2] == ':' {
				path = path[1:] // file:///C:/x on Windows
			}
		}
	}
	absolute, err := filepath.Abs(path)
	if err != nil {
		return KnownFile{}, false
	}
	named, statErr := os.Stat(absolute)
	for _, file := range files {
		known, err := filepath.Abs(file.Path)
		if err != nil {
			continue
		}
		if strings.EqualFold(filepath.Clean(known), filepath.Clean(absolute)) {
			return file, true
		}
		if statErr == nil {
			if info, err := os.Stat(known); err == nil && os.SameFile(info, named) {
				return file, true
			}
		}
	}
	return KnownFile{}, false
}
