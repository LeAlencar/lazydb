package queryeditor

import (
	"strings"
	"testing"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/lealencar/lazydb/internal/completion"
)

func TestCompletionAndSnippetPreserveDraft(t *testing.T) {
	m := setupModel()
	m.SetQuery("-- 東京\nSELECT 名.na\nFROM customers 名")
	m.setCursor(1, utf8.RuneCountInString("SELECT 名.na"))
	owner, sql, caret := m.BeginCompletion(t.Context())
	if caret != utf8.RuneCountInString("-- 東京\nSELECT 名.na") {
		t.Fatalf("rune offset %d", caret)
	}
	m, _ = m.Update(CompletionMsg{owner, completion.Matches{Start: caret - 2, End: caret, Items: []completion.Item{{SQL: "first"}, {SQL: `"name"`, Detail: "TEXT"}}}})
	m, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	for _, size := range [][2]int{{20, 4}, {32, 10}, {80, 24}} {
		m.SetSize(size[0], size[1])
		lines := strings.Split(ansi.Strip(m.View()), "\n")
		if len(lines) != size[1] {
			t.Fatal(lines)
		}
		for _, line := range lines {
			if ansi.StringWidth(line) != size[0] {
				t.Fatalf("bad line at %v: %q", size, line)
			}
		}
		if !strings.Contains(strings.Join(lines, "\n"), "name") {
			t.Fatal(lines)
		}
	}
	if m.SQL() != sql {
		t.Fatal("navigating the menu changed the draft")
	}
	m, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if cmd != nil || m.loading || m.Completing() || owner.Err() == nil {
		t.Fatal("acceptance ran SQL or kept request alive")
	}
	if m.SQL() != "-- 東京\nSELECT 名.\"name\"\nFROM customers 名" {
		t.Fatal(m.SQL())
	}
	m.InsertSQL(",\n  名.city")
	if m.SQL() != "-- 東京\nSELECT 名.\"name\",\n  名.city\nFROM customers 名" {
		t.Fatal(m.SQL())
	}
}

func TestCompletionCancelsAndPreservesResults(t *testing.T) {
	m := setupModel()
	m.SetQuery("SELECT ")
	data := sampleResult()
	m, _ = m.Update(QueryResultMsg{Result: data})
	late, _, _ := m.BeginCompletion(t.Context())
	m, _ = m.Update(keyPress('1'))
	if m.Completing() || late.Err() == nil || m.SQL() != "SELECT 1" {
		t.Fatal("typing should dismiss")
	}
	owner, _, _ := m.BeginCompletion(t.Context())
	m, _ = m.Update(CompletionMsg{late, completion.Matches{Items: []completion.Item{{SQL: "wrong"}}}})
	if !m.menu.pending {
		t.Fatal("late reply replaced current suggestions")
	}
	m, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyF5})
	if cmd != nil || m.loading || m.Completing() || owner.Err() == nil || m.Results() != data {
		t.Fatal("F5 ran a query from the suggestions menu")
	}
	m, _ = m.Update(tea.KeyPressMsg{Code: 'o', Mod: tea.ModCtrl})
	if !m.Browsing() {
		t.Fatal("expected result browsing")
	}
	m.InsertSQL(" WHERE true")
	if m.Browsing() || m.SQL() != "SELECT 1 WHERE true" || m.Results() != data {
		t.Fatal("snippet replaced draft or results")
	}
	ctx, _, _ := m.BeginCompletion(t.Context())
	m.SetFocused(false)
	if ctx.Err() == nil || m.Completing() {
		t.Fatal("focus loss retained pending request")
	}
}
