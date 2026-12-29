package tui

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lealencar/lazydb/internal/db"
)

func TestDraftDemoStartup(t *testing.T) {
	cfg, _ := sessionFixture(t)
	// The usual demo startup compares the editor contents with DemoQuery.
	// Exercise that exact match as well as a proposal containing CLI text.
	for _, sql := range []string{db.DemoQuery, "--conn warehouse\n-- $(echo ignored)\nSELECT 'São Paulo 👩‍💻 e\u0301';\n"} {
		m, err := NewWithDraft(cfg, db.DemoDSN, "", strings.NewReader(sql))
		if err != nil {
			t.Fatal(err)
		}
		defer m.Close()
		step(&m, m.connectCmd()())
		if next := step(&m, schemasMsg{}); next != nil || m.pool == nil || m.queryeditor.Running() ||
			m.queryeditor.Results() != nil || m.profileName != "" || m.activePanel != panelQuery ||
			m.queryeditor.SQL() != sql || !m.dirty() || len(m.buffers) != 1 {
			t.Fatal("demo startup replaced, submitted or marked the proposal clean")
		}
		if frame := checkFrame(t, &m, 32, 12); !strings.Contains(frame, "demo / main") {
			t.Fatal(frame)
		}
	}
}

func TestDraftInput(t *testing.T) {
	path := filepath.Join(t.TempDir(), "private.sql")
	for _, input := range []string{
		"", "\ufeff \r\n", "SELECT '\xff'", "SELECT 'private'\x00", "\tSELECT 1",
		"\x1b[15~", "SELECT 1\rDELETE", "-- \x1b]52;c;private\a", "\u009b15~", "\u202e", "\u2028",
		strings.Repeat("x\n", 10_000), strings.Repeat("x", maxEditorBytes+1),
	} {
		writeFixtureSQL(t, path, input)
		for _, file := range []string{path, ""} {
			if sql, err := readDraft(file, strings.NewReader(input)); err == nil || sql != "" || strings.Contains(err.Error(), "private") {
				t.Fatalf("incorrectly handled invalid %d-byte draft: %v", len(input), err)
			}
		}
	}
	for _, file := range []string{path + ".missing", filepath.Dir(path)} {
		if _, err := readDraft(file, nil); !errors.Is(err, errSQLFile) {
			t.Fatal("accepted non-regular or missing path", err)
		}
	}
	if link := path + ".link"; os.Symlink(path, link) == nil {
		if _, err := readDraft(link, nil); !errors.Is(err, errSQLFile) {
			t.Fatal("accepted symlink", err)
		}
	}
	for _, input := range []string{strings.Repeat("x", maxEditorBytes), strings.Repeat("x\n", 9_999), "\ufeffSELECT '東京'\r\n"} {
		want := strings.ReplaceAll(strings.TrimPrefix(input, "\ufeff"), "\r\n", "\n")
		if sql, err := readDraft("", strings.NewReader(input)); err != nil || sql != want {
			t.Fatalf("failed to preserve %d-byte draft: %v", len(input), err)
		}
	}
}
