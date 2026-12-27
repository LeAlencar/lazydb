package audit

import (
	"errors"
	"os"
	"path/filepath"
)

const (
	current  = "audit.jsonl"
	previous = "audit.1.jsonl"
	lockName = "audit.lock"
	maxBytes = 1 << 20
)

var errUnsafe = errors.New("unsafe audit storage")

// The operator chooses a dedicated local directory beneath trusted parents.
// Anchor all subsequent accesses to this directory, including rotation.
func appendRecord(dir string, line []byte) error {
	if !filepath.IsAbs(dir) || len(line) > maxBytes {
		return errUnsafe
	}
	dir = filepath.Clean(dir)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || !private(info) {
		return errUnsafe
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	if opened, err := root.Stat("."); err != nil || !os.SameFile(info, opened) {
		return errUnsafe
	}

	// Lock a stable file across processes. The data file changes identity
	// when rotated. Closing the descriptor releases the lock even on exit.
	lock, err := openFile(root, lockName)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := exclusive(lock); err != nil {
		return err
	}
	active, err := checkFile(root, current)
	if err != nil {
		return err
	}
	if active != nil && active.Size()+int64(len(line)) > maxBytes {
		if _, err := checkFile(root, previous); err != nil {
			return err
		}
		if err := root.Rename(current, previous); err != nil {
			return err
		}
		active = nil
	}
	f, err := openFile(root, current)
	if err != nil {
		return err
	}
	n, writeErr := f.Write(line)
	if writeErr == nil {
		writeErr = f.Sync()
	} else if n > 0 {
		// A short write (for example on a full disk) must not swallow
		// the next JSON line. Try to restore the last complete boundary.
		var size int64
		if active != nil {
			size = active.Size()
		}
		_ = f.Truncate(size)
	}
	return errors.Join(writeErr, f.Close())
}

func checkFile(root *os.Root, name string) (os.FileInfo, error) {
	info, err := root.Lstat(name)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil || !info.Mode().IsRegular() || !private(info) || info.Size() > maxBytes {
		return nil, errUnsafe
	}
	return info, nil
}

func openFile(root *os.Root, name string) (*os.File, error) {
	info, err := checkFile(root, name)
	if err != nil {
		return nil, err
	}
	f, err := root.OpenFile(name, os.O_CREATE|os.O_RDWR|os.O_APPEND, 0600)
	if err != nil {
		return nil, err
	}
	opened, err := f.Stat()
	if err != nil || !opened.Mode().IsRegular() || !private(opened) || info != nil && !os.SameFile(info, opened) {
		f.Close()
		return nil, errUnsafe
	}
	return f, nil
}
