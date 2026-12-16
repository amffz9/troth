package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
)

// readDocument decodes exactly one JSON document; anything after it is corruption.
func readDocument(path string, target any) (bool, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	name := filepath.Base(path)
	if err != nil {
		return false, &CorruptError{File: name, Detail: "the file could not be read", Err: err}
	}
	if err := decodeExactlyOne(data, target); err != nil {
		return false, &CorruptError{File: name, Detail: describeJSONError(err), Err: err}
	}
	return true, nil
}

func decodeExactlyOne(data []byte, target any) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return err
	}
	var extra json.RawMessage
	if err := decoder.Decode(&extra); err != io.EOF {
		if err == nil {
			return errTrailingData
		}
		return err
	}
	return nil
}

var errTrailingData = errors.New("unexpected data after the document")

// writeAtomic replaces path with data: a temporary file in the same folder is
// written and flushed, renamed over the target, and the folder is flushed so
// the rename itself survives a power loss where the system allows it.
func writeAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	file, err := os.CreateTemp(dir, ".tmp-"+filepath.Base(path)+"-*")
	if err != nil {
		return err
	}
	temporary := file.Name()
	committed := false
	defer func() {
		if !committed {
			file.Close()
			os.Remove(temporary)
		}
	}()
	// Owner-only on Unix. On Windows the folder's ACL, set by the platform
	// package, is what protects the file.
	_ = file.Chmod(0o600)
	if _, err := file.Write(data); err != nil {
		return err
	}
	if err := file.Sync(); err != nil {
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	if err := os.Rename(temporary, path); err != nil {
		return err
	}
	committed = true
	syncFolder(dir)
	return nil
}

// syncFolder flushes the folder entry. Some systems refuse this for folders;
// on those the file system's own journal is what makes the rename durable.
func syncFolder(dir string) {
	if folder, err := os.Open(dir); err == nil {
		_ = folder.Sync()
		folder.Close()
	}
}

// CorruptError says which file could not be used. Its text never quotes the
// file's content; Err keeps the cause for errors.As.
type CorruptError struct {
	File   string
	Detail string
	Err    error
}

func (e *CorruptError) Error() string {
	return fmt.Sprintf("the configuration file %s could not be used: %s", e.File, e.Detail)
}

func (e *CorruptError) Unwrap() error { return e.Err }

// describeJSONError gives a position and kind, never the offending text.
func describeJSONError(err error) string {
	var syntax *json.SyntaxError
	var typeError *json.UnmarshalTypeError
	switch {
	case errors.As(err, &syntax):
		return "invalid JSON at byte " + strconv.FormatInt(syntax.Offset, 10)
	case errors.As(err, &typeError):
		return fmt.Sprintf("a value of the wrong type for field %q at byte %d", typeError.Field, typeError.Offset)
	case errors.Is(err, io.ErrUnexpectedEOF), errors.Is(err, io.EOF):
		return "the document is incomplete"
	case errors.Is(err, errTrailingData):
		return errTrailingData.Error()
	}
	return fmt.Sprintf("the document is not valid (%T)", err)
}
