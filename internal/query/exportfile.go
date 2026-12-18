package query

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"troth/internal/api"
)

// ExportResult writes a result to the file the user chose. The file appears
// whole or not at all: it is written beside its place under another name and
// then put there. An existing file is replaced only when the user said so.
func (e *Engine) ExportResult(ctx context.Context, id api.QueryID, wanted api.ExportWanted) (api.Exported, error) {
	if !filepath.IsAbs(wanted.Path) {
		return api.Exported{}, errors.New("choose where the file goes")
	}
	held, err := e.heldResult(id, wanted.Run, wanted.Result)
	if err != nil {
		return api.Exported{}, err
	}
	written, note, err := held.write(wanted)
	if err != nil {
		return api.Exported{}, err
	}
	done := api.Exported{Path: wanted.Path, Rows: len(held.rows), Note: note}
	if _, err := os.Lstat(wanted.Path); err == nil && !wanted.Replace {
		done.Exists, done.Note = true, fmt.Sprintf("%s is there already. Nothing was written.", filepath.Base(wanted.Path))
		return done, nil
	}
	if err := writeWhole(wanted.Path, written, wanted.Replace); errors.Is(err, fs.ErrExist) {
		done.Exists, done.Note = true, fmt.Sprintf("%s is there already. Nothing was written.", filepath.Base(wanted.Path))
		return done, nil
	} else if err != nil {
		return api.Exported{}, err
	}
	return done, nil
}

// writeWhole writes a file under a passing name in the same folder, then gives
// it its own. Without replace, a file that appeared meanwhile is left alone:
// a hard link fails where a name is taken. Where links cannot be made, the
// rename follows a last look.
func writeWhole(path string, content []byte, replace bool) error {
	passing, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*.part")
	if err != nil {
		return fmt.Errorf("cannot write in that folder: %w", unwrapPath(err))
	}
	name := passing.Name()
	defer os.Remove(name) // after the rename or the link, only a name that is gone
	_, err = passing.Write(content)
	if err == nil {
		err = passing.Sync()
	}
	if closeErr := passing.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return fmt.Errorf("cannot write the file: %w", unwrapPath(err))
	}
	if replace {
		return wrapped(os.Rename(name, path))
	}
	if err := os.Link(name, path); err == nil || errors.Is(err, fs.ErrExist) {
		return err
	}
	if _, err := os.Lstat(path); err == nil {
		return fs.ErrExist
	}
	return wrapped(os.Rename(name, path))
}

func wrapped(err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("cannot put the file there: %w", unwrapPath(err))
}

// unwrapPath leaves out the passing name, which means nothing to the user.
func unwrapPath(err error) error {
	var pathErr *fs.PathError
	if errors.As(err, &pathErr) {
		return pathErr.Err
	}
	var linkErr *os.LinkError
	if errors.As(err, &linkErr) {
		return linkErr.Err
	}
	return err
}
