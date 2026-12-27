package tui

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
)

var errPrivateJSON = errors.New("invalid or non-private state file")

func privateJSONFile(path string) (os.FileInfo, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil || !info.Mode().IsRegular() || runtime.GOOS != "windows" && info.Mode().Perm()&0077 != 0 {
		return nil, errPrivateJSON
	}
	return info, nil
}

func readPrivateJSON[T any](path string, limit int) (*T, error) {
	info, err := privateJSONFile(path)
	if err != nil || info == nil {
		return nil, err
	}
	if info.Size() > int64(limit) {
		return nil, errPrivateJSON
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !os.SameFile(info, opened) {
		return nil, errPrivateJSON
	}
	data, err := io.ReadAll(io.LimitReader(f, int64(limit)+1))
	if err != nil || len(data) > limit {
		return nil, errPrivateJSON
	}
	var value T
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if dec.Decode(&value) != nil || dec.Decode(new(any)) != io.EOF {
		return nil, errPrivateJSON
	}
	return &value, nil
}

// Replace a private snapshot atomically. A nil value removes just this file.
func writePrivateJSON(path string, value any, limit int) error {
	info, err := privateJSONFile(path)
	if err != nil {
		return err
	}
	if value == nil {
		if info != nil {
			return os.Remove(path)
		}
		return nil
	}
	data, err := json.Marshal(value)
	if err != nil || len(data) > limit {
		return errPrivateJSON
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".state-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, writeErr := f.Write(data)
	closeErr := f.Close()
	if writeErr != nil {
		return writeErr
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), path)
}
