// Package durable writes files that must survive a crash or a power cut as a
// whole: either the old contents or the new, never a mix, and on disk (not
// just in the OS's cache) when WriteFile returns. Files whose order on disk
// matters (a save, then the shared ground) are written with it, one after
// the other.
package durable

import (
	"os"
	"path/filepath"
	"runtime"
)

// Hook, when set (tests), runs before every write with the path about to be
// written; an error from it fails the write. Tests use it to look at the disk
// between writes and to make a write fail.
var Hook func(path string) error

// WriteFile replaces path with data: a temp file beside it is written and
// synced, renamed over path, and the directory synced so the rename itself
// is kept.
func WriteFile(path string, data []byte, perm os.FileMode) error {
	if Hook != nil {
		if err := Hook(path); err != nil {
			return err
		}
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, perm)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return err
	}
	return syncDir(filepath.Dir(path))
}

// syncDir syncs a directory's entries. Windows can't open a directory to
// sync it (and keeps renames on its own), so there it's a no-op.
func syncDir(dir string) error {
	if runtime.GOOS == "windows" {
		return nil
	}
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}
