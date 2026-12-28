// Package incremental advances a private cursor only after publishing a
// complete, durable report. Each scope has an independent process lock.
package incremental

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/errcode"
)

var (
	errState     = errors.New("cannot access a valid private report checkpoint beside config.json")
	errBusy      = errcode.Busy.New("another incremental report holds this checkpoint")
	errUncertain = errors.New("CSV published but checkpoint durability is uncertain, verify the window with --dry-run before retrying")
)

// No SQL, profile, paths, mask labels, filter arguments or row data.
type checkpoint struct {
	Definition string `json:"definition"`
	Target     string `json:"target"`
	Upper      string `json:"upper"`
	Checksum   string `json:"checksum"`
}

// Encode an array to avoid ambiguous concatenations of values containing
// separators. Never use a profile name or filter value as a filename.
func digest(parts ...string) string {
	data, _ := json.Marshal(parts)
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func (c checkpoint) checksum(scope string) string {
	return digest("v1", scope, c.Definition, c.Target, c.Upper)
}

func openStore(create bool) (*os.Root, error) {
	path, err := config.Path()
	if err != nil {
		return nil, errState
	}
	dir := filepath.Join(filepath.Dir(path), "report-checkpoints")
	if create {
		if err := os.Mkdir(dir, 0700); err != nil && !errors.Is(err, os.ErrExist) {
			return nil, errState
		}
		// A newly created state directory must itself survive a crash.
		parent, err := os.OpenRoot(filepath.Dir(dir))
		if err != nil {
			return nil, errState
		}
		err = syncDir(parent)
		parent.Close()
		if err != nil {
			return nil, errState
		}
	}
	info, err := os.Lstat(dir)
	if !create && errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil || !info.IsDir() || !private(info) {
		return nil, errState
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, errState
	}
	if opened, err := root.Stat("."); err != nil || !os.SameFile(info, opened) || !private(opened) {
		root.Close()
		return nil, errState
	}
	return root, nil
}

func openPrivate(root *os.Root, name string, flags int) (*os.File, error) {
	info, err := root.Lstat(name)
	if errors.Is(err, os.ErrNotExist) {
		if flags&os.O_CREATE == 0 {
			return nil, nil
		}
	} else if err != nil || !info.Mode().IsRegular() || !private(info) {
		return nil, errState
	}
	f, err := root.OpenFile(name, flags, 0600)
	if err != nil {
		return nil, errState
	}
	opened, err := f.Stat()
	current, statErr := root.Lstat(name)
	if err != nil || statErr != nil || !opened.Mode().IsRegular() || !private(opened) || !os.SameFile(opened, current) {
		f.Close()
		return nil, errState
	}
	return f, nil
}

// Never unlink the lock. The OS releases it on process exit, while replacing
// a checkpoint cannot move a concurrent writer to a different lock inode.
func lock(root *os.Root, scope string) (*os.File, error) {
	f, err := openPrivate(root, scope+".lock", os.O_CREATE|os.O_RDWR)
	if err != nil {
		return nil, err
	}
	if tryLock(f) != nil {
		f.Close()
		return nil, errBusy
	}
	return f, nil
}

func load(root *os.Root, scope string) (*checkpoint, error) {
	if root == nil {
		return nil, nil // first dry run
	}
	f, err := openPrivate(root, scope+".json", os.O_RDONLY)
	if err != nil || f == nil {
		return nil, err
	}
	defer f.Close()
	const maxBytes = 1024
	data, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	var c checkpoint
	if err != nil || len(data) > maxBytes || json.Unmarshal(data, &c) != nil || c.Checksum != c.checksum(scope) {
		return nil, errState
	}
	canonical, _ := json.Marshal(c)
	if !bytes.Equal(data, canonical) {
		return nil, errState
	}
	return &c, nil
}

func (c checkpoint) save(ctx context.Context, root *os.Root, scope string) error {
	c.Checksum = c.checksum(scope)
	data, err := json.Marshal(c)
	if err != nil {
		return errState
	}
	tmp := ".checkpoint-" + rand.Text()
	f, err := root.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return errState
	}
	defer root.Remove(tmp)
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err != nil || closeErr != nil {
		return errState
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if root.Rename(tmp, scope+".json") != nil {
		return errState
	}
	if syncDir(root) != nil {
		// The rename may already be durable. Never delete the output here.
		return errUncertain
	}
	return nil
}
