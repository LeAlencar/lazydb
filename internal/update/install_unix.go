//go:build linux || darwin

package update

import (
	"context"
	"crypto/rand"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"syscall"

	"golang.org/x/sys/unix"
)

type installation struct {
	dir              string
	parent, original os.FileInfo
}

func installedBinary() *installation {
	if os.Geteuid() == 0 || os.Geteuid() != os.Getuid() {
		return nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return nil
	}
	path, err := os.Executable()
	if err != nil {
		return nil
	}
	// Linux resolves symlinks in os.Executable. Check how we were invoked
	// as well, so a package manager's link is never followed for an update.
	invoked, err := exec.LookPath(os.Args[0])
	if err != nil {
		return nil
	}
	invoked, err = filepath.Abs(invoked)
	if err != nil || invoked != path {
		return nil
	}
	t := inspect(home, path)
	if t != nil && runtime.GOOS == "linux" {
		running, err := os.Stat("/proc/self/exe")
		if err != nil || !os.SameFile(t.original, running) {
			return nil
		}
	}
	return t
}

func owned(info os.FileInfo) bool {
	stat := info.Sys().(*syscall.Stat_t)
	return int(stat.Uid) == os.Geteuid() && info.Mode().Perm()&0022 == 0 &&
		(info.IsDir() || info.Mode().IsRegular() && stat.Nlink == 1)
}

func inspect(home, path string) *installation {
	if !filepath.IsAbs(home) || home == "/" || (path != filepath.Join(home, "bin", "lazydb") &&
		path != filepath.Join(home, ".local", "bin", "lazydb")) {
		return nil
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil || resolved != path {
		return nil
	}
	dir := filepath.Dir(path)
	parent, err := os.Lstat(dir)
	if err != nil || !parent.IsDir() || !owned(parent) || parent.Mode().Perm()&0300 != 0300 {
		return nil
	}
	file, err := os.Lstat(path)
	if err != nil || !owned(file) || !file.Mode().IsRegular() || file.Mode() != file.Mode().Perm() ||
		file.Mode().Perm()&0700 != 0700 {
		return nil
	}
	return &installation{dir, parent, file}
}

var errReplace = errors.New("cannot replace lazydb. Close other updates, check ownership and write access, or " + manual)

func (t *installation) unchanged(info os.FileInfo) bool {
	return os.SameFile(info, t.original) && owned(info) && info.Mode() == t.original.Mode() &&
		info.Size() == t.original.Size() && info.ModTime().Equal(t.original.ModTime())
}

func (t *installation) replace(ctx context.Context, binary []byte) error {
	root, err := os.OpenRoot(t.dir)
	if err != nil {
		return errReplace
	}
	defer root.Close()
	parent, err := root.Stat(".")
	if err != nil || !os.SameFile(parent, t.parent) || !owned(parent) {
		return errReplace
	}
	// Serialize competing updaters on the original inode. Recheck its name
	// just before the single rename, since downloads can take a while.
	old, err := root.OpenFile("lazydb", os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return errReplace
	}
	defer old.Close()
	info, err := old.Stat()
	if err != nil || !t.unchanged(info) || unix.Flock(int(old.Fd()), unix.LOCK_EX|unix.LOCK_NB) != nil {
		return errReplace
	}
	name := ".lazydb-" + rand.Text()
	tmp, err := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return errReplace
	}
	defer root.Remove(name)
	staged, err := tmp.Stat()
	if err == nil {
		_, err = tmp.Write(binary)
	}
	if err == nil {
		err = tmp.Chmod(t.original.Mode().Perm())
	}
	if err == nil {
		err = tmp.Sync()
	}
	if closeErr := tmp.Close(); err != nil || closeErr != nil {
		return errReplace
	}
	named, err := root.Lstat(name)
	if err != nil || !os.SameFile(named, staged) || !owned(named) || named.Size() != int64(len(binary)) {
		return errReplace
	}
	info, err = root.Lstat("lazydb")
	if err != nil || !t.unchanged(info) {
		return errReplace
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := root.Rename(name, "lazydb"); err != nil {
		return errReplace
	}
	return nil
}
