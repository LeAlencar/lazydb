package tui

import (
	"context"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
)

type markerBackend struct{ db.Backend }

func (markerBackend) ExecuteBatches(context.Context, string, func(*db.QueryResult) error) (*db.QueryResult, error) {
	return nil, &pgconn.PgError{Code: "42601", Position: 8, Message: "private\x1b[2J"}
}

func TestPlainSQLMarkerDemo(t *testing.T) {
	m, drive := plainApp(t, &config.Config{}, db.DemoDSN)
	m.pool = markerBackend{m.pool}
	key := bookmarkKeys(m, drive)
	key(":")
	const sql = "SELECT );"
	origin := m.sqlBuffer
	run := startSQL(t, m, sql)
	reply := run()
	key(controlKey('b'), "a", sql)
	step(m, reply)
	if m.queryeditor.CanJumpToError() || !origin.queryeditor.CanJumpToError() || m.queryeditor.SQL() != sql {
		t.Fatal("error crossed identical buffers")
	}
	key(controlKey('b'), "[")
	checkCues(t, m, panelQuery, "^ SQL syntax error", "line 1, column 8", "alt+e jump")
	t.Log("\n" + checkFrame(t, m, 32, 12))
	key(controlKey('k'), "jump to sql error")
	entries := m.matches()
	if len(entries) == 0 || entries[0].action != "jump-error" {
		t.Fatal("missing jump action")
	}
	if p := m.palettePreview(entries[0]); p.target != m.label() || p.shortcut != "alt+e" || p.effect != "Reveal SQL error marker" {
		t.Fatal("missing buffer-specific palette preview")
	}
	key(tea.KeyEnter)
	if frame := checkFrame(t, m, 80, 24); !strings.Contains(frame, "Col 8") || strings.Contains(frame, "private") || m.hasRunningSQL() {
		t.Fatal(frame)
	}
	key(tea.KeyLeft, tea.KeyPressMsg{Code: 'e', Mod: tea.ModAlt}, "x")
	if m.queryeditor.SQL() != "SELECT x);" || m.queryeditor.CanJumpToError() {
		t.Fatal("jump edited SQL or typing retained marker")
	}

	run = startSQL(t, m, sql)
	late := run()
	key(controlKey('x'))
	newRun := startSQL(t, m, sql)
	step(m, late)
	if !m.queryeditor.Running() || m.queryeditor.CanJumpToError() {
		t.Fatal("cancelled run marked a new submission")
	}
	reply = newRun()
	step(m, reply)
	if !m.queryeditor.CanJumpToError() {
		t.Fatal("new run missing marker")
	}
	m.addWorkspace("other")
	m.activate(0)
	m.closeCurrent()
	step(m, reply)
	if origin.queryeditor.CanJumpToError() || m.queryeditor.CanJumpToError() {
		t.Fatal("closed tab retained or regained a marker")
	}
}
