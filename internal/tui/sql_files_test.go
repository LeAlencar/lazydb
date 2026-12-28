package tui

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func writeFixtureSQL(t *testing.T, path, sql string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(sql), 0600); err != nil {
		t.Fatal(err)
	}
}

func checkFixtureSQL(t *testing.T, path, sql string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil || string(data) != sql {
		t.Fatalf("wrong SQL file content, read %d bytes (%v)", len(data), err)
	}
}

func TestSQLFileOpenSwitchSaveAs(t *testing.T) {
	m, drive := demoApp(t)
	key := bookmarkKeys(m, drive)
	dir := t.TempDir()
	name := "東京 São Paulo.sql"
	path, copyPath := filepath.Join(dir, name), filepath.Join(dir, "copy.sql")
	const sql = "SELECT 'é' AS city;\r\n-- 東京"
	writeFixtureSQL(t, path, sql)
	origin, pool := m.sqlBuffer, m.pool
	key(":", controlKey('r'), "unsaved", controlKey('b'), "o")
	key(tea.PasteMsg{Content: path}, tea.KeyEnter)
	file := m.sqlBuffer
	if len(m.buffers) != 2 || file == origin || m.path != path || m.dirty() || m.queryeditor.SQL() != strings.ReplaceAll(sql, "\r\n", "\n") ||
		m.queryeditor.Results() != nil || m.queryeditor.Running() || m.pool != pool || origin.queryeditor.SQL() != "unsaved" {
		t.Fatal("open changed an existing draft, lost exact SQL or ran it")
	}
	key("!")
	for _, width := range []int{32, 48, 80, 120} {
		view := checkFrame(t, m, width, 12)
		if !strings.Contains(view, "*2 東京") || !strings.Contains(view, "demo / main") {
			t.Fatalf("active file, dirty state or target missing at %d\n%s", width, view)
		}
	}
	key(controlKey('b'), "e")
	if frame := checkFrame(t, m, 32, 12); !strings.Contains(frame, "*Draft 1") || !strings.Contains(frame, "*2 東京") {
		t.Fatal(frame)
	}
	key(tea.KeyUp, tea.KeyEnter, controlKey('b'), "o", tea.PasteMsg{Content: path}, tea.KeyEnter)
	if len(m.buffers) != 2 || m.sqlBuffer != file || !m.dirty() || !strings.HasSuffix(m.queryeditor.SQL(), "!") {
		t.Fatal("opening the same path replaced unsaved changes")
	}
	key(controlKey('b'), "f")
	checkFixtureSQL(t, path, sql+"!")
	if m.dirty() {
		t.Fatal("save did not mark clean")
	}
	key("?", controlKey('b'), "S", tea.PasteMsg{Content: copyPath}, tea.KeyEnter)
	checkFixtureSQL(t, copyPath, sql+"!?")
	checkFixtureSQL(t, path, sql+"!")
	if m.path != copyPath || m.dirty() {
		t.Fatal("Save As did not rebind only the active buffer")
	}
	info, err := os.Stat(copyPath)
	if err != nil || runtime.GOOS != "windows" && info.Mode().Perm() != 0600 {
		t.Fatal("new file must be private")
	}
	key(controlKey('b'), "[", controlKey('s'), tea.PasteMsg{Content: copyPath}, tea.KeyEnter)
	if m.dialog == nil || m.dialog.mode != sqlPathDialog || !strings.Contains(m.dialog.lines[0], "Already open") {
		t.Fatal("save into another open buffer allowed")
	}
	key(tea.KeyEscape)
	checkFixtureSQL(t, copyPath, sql+"!?")
}

func TestSQLFileConflictChecksAgainBeforeOverwrite(t *testing.T) {
	m, drive := demoApp(t)
	key := bookmarkKeys(m, drive)
	path := filepath.Join(t.TempDir(), "query.sql")
	writeFixtureSQL(t, path, "SELECT 1")
	key(controlKey('b'), "o", tea.PasteMsg{Content: path}, tea.KeyEnter, "0")
	mod := m.file.info.ModTime()
	writeFixtureSQL(t, path, "SELECT 2")
	if err := os.Chtimes(path, mod, mod); err != nil {
		t.Fatal(err)
	}
	key(controlKey('s'), tea.KeyEnter)
	if m.dialog == nil || m.dialog.mode != sqlOverwriteDialog || !m.dirty() {
		t.Fatal("missed external write with same size and timestamp")
	}
	if frame := checkFrame(t, m, 32, 12); !strings.Contains(frame, "changed on disk") || !strings.Contains(frame, "overwrite") {
		t.Fatal(frame)
	}
	key(tea.KeyEscape)
	checkFixtureSQL(t, path, "SELECT 2")
	key(controlKey('s'))
	writeFixtureSQL(t, path, "SELECT 3")
	key(controlKey('y'))
	if m.dialog == nil || m.dialog.mode != sqlOverwriteDialog || !m.dirty() {
		t.Fatal("stale confirmation replaced a later edit")
	}
	checkFixtureSQL(t, path, "SELECT 3")
	key(controlKey('y'))
	if m.dialog != nil || m.dirty() {
		t.Fatal("confirmed save did not complete")
	}
	checkFixtureSQL(t, path, "SELECT 10")
	key("1")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	key(controlKey('s'))
	if m.dialog == nil || m.dialog.mode != sqlOverwriteDialog || !strings.Contains(m.dialog.lines[0], "removed") {
		t.Fatal("silent recreation of removed file")
	}
	key(tea.KeyEscape)
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("cancel recreated file")
	}
	key(controlKey('s'), controlKey('y'))
	checkFixtureSQL(t, path, "SELECT 101")
	key(controlKey('b'), "a", "SELECT 9", controlKey('s'), tea.PasteMsg{Content: path}, tea.KeyEnter)
	key(tea.KeyEscape, controlKey('b'), "[", controlKey('b'), "d", controlKey('s'), tea.PasteMsg{Content: path}, tea.KeyEnter)
	if m.dialog == nil || m.dialog.mode != sqlOverwriteDialog || m.path != "" || !m.dirty() {
		t.Fatal("existing destination changed without confirmation")
	}
	key(tea.KeyEscape)
	checkFixtureSQL(t, path, "SELECT 101")
}

func TestSQLFileInvalidInputsAndCancelledWrite(t *testing.T) {
	m, drive := demoApp(t)
	key := bookmarkKeys(m, drive)
	dir := t.TempDir()
	path := filepath.Join(dir, "input.sql")
	origin := m.sqlBuffer
	key(":", controlKey('r'), "keep")
	for _, data := range []string{"bad\x00SQL", "invalid\xff", "a\tb", strings.Repeat("x", maxEditorBytes+1)} {
		writeFixtureSQL(t, path, data)
		key(controlKey('b'), "o", tea.PasteMsg{Content: path}, tea.KeyEnter)
		if m.dialog == nil || m.dialog.mode != messageDialog || m.sqlBuffer != origin || m.queryeditor.SQL() != "keep" || len(m.buffers) != 1 {
			t.Fatal("failed open changed or truncated the draft")
		}
		key(tea.KeyEscape)
	}
	key(controlKey('b'), "o", tea.PasteMsg{Content: path + "\nsecond"})
	if m.dialog.input.Value() != "" {
		t.Fatal("accepted multiline path")
	}
	key(tea.KeyEscape)
	writeFixtureSQL(t, path, "keep")
	version, _, err := readSQLFile(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, _, err := writeSQLFile(ctx, path, "discard", version, false); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	checkFixtureSQL(t, path, "keep")
	if files, err := os.ReadDir(dir); err != nil || len(files) != 1 {
		t.Fatal("cancel left a staged file")
	}
	if _, _, err := readSQLFile(dir); err == nil {
		t.Fatal("directory accepted as SQL")
	}
	if runtime.GOOS != "windows" {
		link := filepath.Join(dir, "link.sql")
		if err := os.Symlink(path, link); err != nil {
			t.Fatal(err)
		}
		if _, _, err := writeSQLFile(t.Context(), link, "bad", sqlFile{}, false); err == nil {
			t.Fatal("wrote through a symlink")
		}
		checkFixtureSQL(t, path, "keep")
	}
}

func TestSQLFileDifferentWorkspacesCheckEachOther(t *testing.T) {
	m, drive := demoApp(t)
	key := bookmarkKeys(m, drive)
	path := filepath.Join(t.TempDir(), "shared.sql")
	writeFixtureSQL(t, path, "SELECT 1")
	open := func() { key(controlKey('b'), "o", tea.PasteMsg{Content: path}, tea.KeyEnter) }
	open()
	first := m.sqlBuffer
	key("0", controlKey('b'), "c")
	open()
	if first == m.sqlBuffer || m.queryeditor.SQL() != "SELECT 1" {
		t.Fatal("another connection acquired unsaved text")
	}
	key("1", controlKey('s'), controlKey('b'), "p", controlKey('s'))
	if m.sqlBuffer != first || m.dialog == nil || m.dialog.mode != sqlOverwriteDialog || m.queryeditor.SQL() != "SELECT 10" {
		t.Fatal("unnoticed conflict between tabs")
	}
	key(tea.KeyEscape)
	checkFixtureSQL(t, path, "SELECT 11")
}
