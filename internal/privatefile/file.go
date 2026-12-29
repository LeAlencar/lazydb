// Package privatefile handles private CLI files and local snapshot keys.
package privatefile

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"

	"github.com/lealencar/lazydb/internal/config"
)

// Publish only a complete private file. A link cannot overwrite a concurrent
// winner, an existing file or a symlink.
func Publish(ctx context.Context, path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".lazydb-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, writeErr := f.Write(data)
	if err := errors.Join(writeErr, f.Close(), ctx.Err()); err != nil {
		return err
	}
	return os.Link(f.Name(), path)
}

// Read accepts a bounded regular file and rejects a final symlink.
func Read(path string, maxBytes int64) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > maxBytes || runtime.GOOS != "windows" && info.Mode().Perm()&0077 != 0 {
		return nil, errors.New("expected a private regular file within the size limit")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if opened, err := f.Stat(); err != nil || !os.SameFile(info, opened) {
		return nil, errors.New("private file changed")
	}
	data, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil || int64(len(data)) != info.Size() {
		return nil, errors.New("cannot read private file")
	}
	return data, nil
}

// Key reads a named key beside config.json, optionally creating it once.
func Key(name string, create bool) ([]byte, error) {
	path, err := config.Path()
	if err != nil {
		return nil, err
	}
	dir := filepath.Dir(path)
	path = filepath.Join(dir, name)
	key, err := Read(path, 32)
	if create && errors.Is(err, os.ErrNotExist) {
		if err := os.MkdirAll(dir, 0700); err != nil {
			return nil, err
		}
		key = make([]byte, 32)
		rand.Read(key)
		if err := Publish(context.Background(), path, key); err == nil {
			return key, nil
		} else if !errors.Is(err, os.ErrExist) {
			return nil, err
		}
		key, err = Read(path, 32)
	}
	if err != nil || len(key) != 32 {
		return nil, errors.New("expected a private key")
	}
	return key, nil
}

// Cipher opens the existing snapshot format. A read never creates a missing key.
func Cipher(name string, create bool) (cipher.AEAD, error) {
	key, err := Key(name, create)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCMWithRandomNonce(block)
}
