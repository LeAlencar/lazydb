package tui

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/lealencar/lazydb/internal/db"
)

const (
	sessionVersion  = 1
	maxSessionAge   = 7 * 24 * time.Hour
	maxSessionTabs  = 8
	maxSessionBytes = 512 << 10
	maxDraftBytes   = 16 << 10
	maxFilterBytes  = 8 << 10
)

// A session is an allowlist. Never encode a workspace, connection, editor or
// bookmark: even a page cursor can contain a primary key from a result row.
type savedSession struct {
	Version int        `json:"version"`
	SavedAt time.Time  `json:"saved_at"`
	Current int        `json:"current"`
	Tabs    []savedTab `json:"tabs"`
}

type savedTab struct {
	Profile      string      `json:"profile"`
	Target       string      `json:"target"`
	Panel        panel       `json:"panel"`
	ShowQuery    bool        `json:"show_query,omitempty"`
	FullQuery    bool        `json:"full_query,omitempty"`
	HideExplorer bool        `json:"hide_explorer,omitempty"`
	Zoomed       bool        `json:"zoomed,omitempty"`
	Width        int         `json:"width,omitempty"`
	Height       int         `json:"height,omitempty"`
	Table        *savedTable `json:"table,omitempty"`
	Draft        string      `json:"draft,omitempty"`
}

type savedTable struct {
	Schema  string      `json:"schema"`
	Name    string      `json:"name"`
	Tab     int         `json:"tab,omitempty"`
	Pin     string      `json:"pin,omitempty"`
	Sort    string      `json:"sort,omitempty"`
	Desc    bool        `json:"desc,omitempty"`
	Filters []db.Filter `json:"filters,omitempty"`
	// Do not silently widen a query when a predicate was omitted.
	SelectOnly bool `json:"select_only,omitempty"`
}

var errSession = errors.New("invalid or non-private workspace session")

func sessionFile(path string) (os.FileInfo, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil || !info.Mode().IsRegular() || runtime.GOOS != "windows" && info.Mode().Perm()&0077 != 0 {
		return nil, errSession
	}
	return info, nil
}

func readSession(path string, now time.Time) (*savedSession, error) {
	info, err := sessionFile(path)
	if err != nil || info == nil {
		return nil, err
	}
	if info.Size() > maxSessionBytes {
		return nil, errSession
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !os.SameFile(info, opened) {
		return nil, errSession
	}
	data, err := io.ReadAll(io.LimitReader(f, maxSessionBytes+1))
	if err != nil || len(data) > maxSessionBytes {
		return nil, errSession
	}
	var s savedSession
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if dec.Decode(&s) != nil || dec.Decode(new(any)) != io.EOF ||
		s.Version != sessionVersion || len(s.Tabs) == 0 || len(s.Tabs) > maxSessionTabs ||
		s.Current < 0 || s.Current >= len(s.Tabs) || s.SavedAt.IsZero() || s.SavedAt.After(now) {
		return nil, errSession
	}
	if now.Sub(s.SavedAt) >= maxSessionAge {
		return nil, os.Remove(path)
	}
	return &s, nil
}

func writeSession(path string, s savedSession) error {
	info, err := sessionFile(path)
	if err != nil {
		return err
	}
	if len(s.Tabs) == 0 {
		if info != nil {
			return os.Remove(path)
		}
		return nil
	}
	data, err := json.Marshal(s)
	if err != nil || len(data) > maxSessionBytes || len(s.Tabs) > maxSessionTabs {
		return errSession
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".session-*")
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
