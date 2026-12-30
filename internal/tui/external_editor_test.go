package tui

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/kballard/go-shellquote"
	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
)

func TestEditorInterruptDeliveryOrder(t *testing.T) {
	for _, tc := range []struct {
		name                      string
		observed, before, dismiss bool
	}{
		{"before editorDone", true, true, false},
		{"after editorDone", true, false, false},
		{"after dismissal", true, false, true},
		{"unrelated editor failure", false, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := testApp(t)
			typeText(&m, ":SELECT 1")
			e := &externalEditor{tab: m.workspace, buffer: m.sqlBuffer, interrupted: tc.observed}
			m.editor = e
			sig := tea.InterruptMsg{}
			if tc.before && FilterEditorInterrupt(m, sig) != nil {
				t.Fatal("editor interrupt reached the browser during handoff")
			}
			step(&m, editorDone{editor: e, err: errors.New("editor failed")})
			if m.dialog == nil || m.queryeditor.SQL() != "SELECT 1" {
				t.Fatal("editor failure did not preserve the draft")
			}
			if tc.dismiss {
				step(&m, tea.KeyPressMsg{Code: tea.KeyEsc})
			}
			if FilterEditorInterrupt(m, controlKey('c')) == nil || FilterEditorInterrupt(m, tea.QuitMsg{}) == nil {
				t.Fatal("normal quit input was suppressed")
			}
			wantDrop := tc.observed && !tc.before && !tc.dismiss
			if (FilterEditorInterrupt(m, sig) == nil) != wantDrop || FilterEditorInterrupt(m, sig) == nil {
				t.Fatal("only one interrupt from the editor may be consumed")
			}
		})
	}
}

const (
	editorDraft = "  SELECT 'São Paulo'\n-- 東京  "
	editedDraft = "  SELECT '東京';\nSELECT 2;  \n"
)

func fakeEditorCommand(t *testing.T, action string) string {
	t.Helper()
	t.Setenv("GORACE", "atexit_sleep_ms=0")
	t.Setenv("LAZYDB_DSN", "fixture")
	return shellquote.Join(os.Args[0], "-test.run=^TestFakeEditor$", "--", action) + ` "one argument" $HOME`
}

// This subprocess exercises literal argv, atomic saves, cleanup of backups
// and nonzero exits without depending on a particular installed editor.
func TestFakeEditor(t *testing.T) {
	if len(os.Args) < 7 || os.Args[2] != "--" {
		return
	}
	if len(os.Args) != 7 || os.Args[4] != "one argument" || os.Args[5] != "$HOME" || os.Getenv("LAZYDB_DSN") != "" {
		t.Fatal("unexpected editor arguments or environment")
	}
	path := os.Args[6]
	if !filepath.IsAbs(path) || filepath.Ext(path) != ".sql" {
		t.Fatal("expected absolute SQL path")
	}
	if runtime.GOOS != "windows" {
		for name, want := range map[string]os.FileMode{path: 0600, filepath.Dir(path): 0700} {
			if info, err := os.Stat(name); err != nil || info.Mode().Perm() != want {
				t.Fatal("non-private file or directory")
			}
		}
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != editorDraft {
		t.Fatal("draft did not arrive intact")
	}
	if os.Args[3] == "cancel" {
		return
	}
	if err := os.Rename(path, path+"~"); err != nil {
		t.Fatal(err)
	}
	text := strings.ReplaceAll(editedDraft, "\n", "\r\n")
	switch os.Args[3] {
	case "missing":
		return
	case "symlink":
		if err := os.Symlink(path+"~", path); err != nil {
			t.Fatal(err)
		}
		return
	case "large":
		text = strings.Repeat("x", maxEditorBytes+1)
	case "empty":
		text = ""
	}
	if err := os.WriteFile(path, []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
	if os.Args[3] == "fail" {
		os.Exit(9)
	}
}

func TestExternalEditorFiles(t *testing.T) {
	for _, action := range []string{"cancel", "empty", "fail", "missing", "symlink", "large"} {
		t.Run(action, func(t *testing.T) {
			if action == "symlink" && runtime.GOOS == "windows" {
				t.Skip("creating symlinks may require elevated permissions")
			}
			t.Setenv("VISUAL", "  ")
			t.Setenv("EDITOR", fakeEditorCommand(t, action))
			m := testApp(t)
			typeText(&m, ":")
			m.queryeditor.SetQuery(editorDraft)
			step(&m, controlKey('g'))
			e := m.editor
			if e == nil || step(&m, controlKey('g')) != nil {
				t.Fatal("expected a single editor command")
			}
			err := e.Run()
			if _, statErr := os.Stat(filepath.Dir(e.Args[len(e.Args)-1])); !errors.Is(statErr, os.ErrNotExist) {
				t.Fatal("temporary editor directory left behind")
			}
			step(&m, editorDone{e, err})
			want := editorDraft
			if action == "empty" {
				want = ""
			}
			if m.queryeditor.SQL() != want || m.activePanel != panelQuery || m.cancelQuery != nil || m.editor != nil {
				t.Fatal("unexpected draft, focus or execution state")
			}
			if failed := action != "cancel" && action != "empty"; failed != (err != nil) || failed != (m.dialog != nil) {
				t.Fatalf("unexpected editor failure: %v", err)
			}
		})
	}
}

func TestExternalEditorInvalidCommand(t *testing.T) {
	for _, command := range []string{"", "editor 'unfinished", "missing-lazydb-editor-test"} {
		t.Setenv("VISUAL", command)
		t.Setenv("EDITOR", "")
		m := testApp(t)
		typeText(&m, ":SELECT 1")
		if step(&m, controlKey('g')) != nil || m.editor != nil || m.dialog == nil || m.queryeditor.SQL() != "SELECT 1" {
			t.Fatal("missing or invalid editor changed draft or started a command")
		}
		for _, width := range []int{32, 80} {
			if !strings.Contains(checkFrame(t, &m, width, 12), "VISUAL") {
				t.Fatal("missing setup hint")
			}
		}
	}
}

func TestExternalEditorStaleAndUnrepresentableEdits(t *testing.T) {
	for _, tc := range []struct{ name, text string }{
		{"draft", "SELECT 2"}, {"tab", "SELECT 2"}, {"closed", "SELECT 2"},
		{"control", "a\x1bb"}, {"tab character", "a\tb"}, {"invalid", "a\xffb"},
		{"lines", strings.Repeat("x\n", 10000)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := testApp(t)
			defer func() { m.Close() }()
			original := m.workspace
			typeText(&m, ":SELECT 1")
			e := &externalEditor{tab: original, buffer: original.sqlBuffer, before: m.queryeditor.SQL(), after: tc.text}
			m.editor = e
			want := e.before
			switch tc.name {
			case "draft":
				typeText(&m, "0")
				want += "0"
			case "tab", "closed":
				m.addWorkspace("other")
				m.queryeditor.SetQuery(want)
				if tc.name == "closed" {
					m.activate(0)
					m.closeCurrent()
				}
			}
			if step(&m, editorDone{editor: e}) != nil || original.queryeditor.SQL() != want || m.queryeditor.SQL() != want {
				t.Fatal("overwrote existing draft")
			}
			if (m.dialog != nil) != (m.workspace == original) {
				t.Fatal("error missing or routed to another tab")
			}
		})
	}
}

func TestExternalEditorBeforeDemoStartup(t *testing.T) {
	m := NewWithDSN(&config.Config{}, db.DemoDSN)
	defer m.Close()
	m.editor = &externalEditor{tab: m.workspace, buffer: m.sqlBuffer, before: db.DemoQuery, after: "SELECT 2"}
	step(&m, editorDone{editor: m.editor})
	if cmd := step(&m, schemasMsg{}); cmd != nil || m.queryeditor.SQL() != "SELECT 2" {
		t.Fatal("pending demo startup submitted the edited SQL")
	}
}
