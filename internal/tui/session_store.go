package tui

import (
	"errors"
	"os"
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

func readSession(path string, now time.Time) (*savedSession, error) {
	s, err := readPrivateJSON[savedSession](path, maxSessionBytes)
	if err != nil || s == nil {
		return nil, err
	}
	if s.Version != sessionVersion || len(s.Tabs) == 0 || len(s.Tabs) > maxSessionTabs ||
		s.Current < 0 || s.Current >= len(s.Tabs) || s.SavedAt.IsZero() || s.SavedAt.After(now) {
		return nil, errSession
	}
	if now.Sub(s.SavedAt) >= maxSessionAge {
		return nil, os.Remove(path)
	}
	return s, nil
}

func writeSession(path string, s savedSession) error {
	if len(s.Tabs) == 0 {
		return writePrivateJSON(path, nil, maxSessionBytes)
	}
	if len(s.Tabs) > maxSessionTabs {
		return errSession
	}
	return writePrivateJSON(path, s, maxSessionBytes)
}
