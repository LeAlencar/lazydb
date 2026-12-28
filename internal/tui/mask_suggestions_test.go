package tui

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/lealencar/lazydb/internal/export"
	"github.com/lealencar/lazydb/internal/render"
)

func TestMaskSuggestionExportFailure(t *testing.T) {
	for _, known := range []error{errSQLRerun, export.ErrGridColumnsChanged} {
		if exportFailure(errors.Join(known, errors.New("private-cell"))) != known.Error() {
			t.Fatal("lost safe export diagnostic or exposed driver detail")
		}
	}
	m, _ := demoApp(t)
	m.startExport("page", "csv")
	m.finishExport(dialogResult{owner: m.dialog, err: errors.New("unmasked private-cell")})
	if !strings.Contains(m.dialog.title, "failed") || strings.Contains(strings.Join(m.dialog.lines, " "), "private-cell") {
		t.Fatal("export diagnostic exposed a driver value")
	}
}

func TestExportMaskSuggestions(t *testing.T) {
	m, dispatch := demoApp(t)
	typeText(m, ":")
	dispatch(startSQL(t, m, "SELECT 'keep' AS email, 'private-phone' AS celular, 'private-email' AS email, 'private-id' AS id, NULL AS CPF"))
	step(m, controlKey('o'))
	grid := m.columnGrid()
	grid.Arrange([]render.Column{{Index: 2}, {Index: 3}, {Index: 1, Hidden: true}, {Index: 0}, {Index: 4}})
	press := func(code rune) { dispatch(step(m, tea.KeyPressMsg{Code: code})) }
	m.startExport("results", "json")
	e := m.dialog.export
	checkExportFrames(t, m, "3 suggested", "1 hidden")
	path := filepath.Join(t.TempDir(), "out.json")
	step(m, tea.PasteMsg{Content: path})
	press(tea.KeyEnter)
	checkExportFrames(t, m, "0 masked", "a mask suggested")
	view := checkFrame(t, m, 100, 30)
	if !strings.Contains(view, `#3 "email" · suggested (email)`) || strings.Contains(view, "celular") || strings.Contains(view, "private-") {
		t.Fatal("review included a cell, hidden column or missed a suggestion")
	}
	press(tea.KeyF4)
	checkExportFrames(t, m, "[email?]", "a mask suggested")
	press(tea.KeyDown)
	press(tea.KeySpace) // manually mask id
	press('a')
	press('a')
	if !slices.Equal(e.masked, []bool{true, false, true, true, true}) {
		t.Fatal("accept all changed a hidden mask or lost a manual mask")
	}
	press(tea.KeyEnter)
	press(tea.KeyF3)
	press(tea.KeyEnter)
	view = checkFrame(t, m, 100, 30)
	if !strings.Contains(view, `#2 [hidden] "celular" · suggested (phone)`) {
		t.Fatal("missing hidden field in all-column review")
	}
	press('a')
	checkExportFrames(t, m, "5 masked")
	press(tea.KeyF4)
	press(tea.KeySpace) // restore first duplicate
	press(tea.KeyEnter)
	press(tea.KeyF3)
	press(tea.KeyEnter)
	checkExportFrames(t, m, "3 masked", "ctrl+y save snapshot")
	noReportFiles(t, path)
	dispatch(step(m, controlKey('y')))
	raw, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(raw), `"columns":["email","id","email","CPF"]`) ||
		!strings.Contains(string(raw), `"rows":[["[REDACTED]","[REDACTED]","keep",null]]`) ||
		!strings.Contains(strings.Join(m.dialog.lines, " "), "Masked columns  #3, #4, #5") {
		t.Fatal("receipt or exported positions differ from review", err)
	}
	if grid.Data.Rows[0][2] != "private-email" || m.activePanel != panelQuery {
		t.Fatal("masking changed the underlying data or focus")
	}
}

func TestSavedReportMaskSuggestions(t *testing.T) {
	m, dispatch, _ := reportApp(t, `SELECT 'private-required' AS email, 'private-extra' AS tag, 'private-phone' AS telefone, NULL AS telefone, 'private-note' AS "note [PII]"`)
	reportProfiles(t, m)
	m.profileName = "first"
	pickReport(t, m, dispatch)
	path := filepath.Join(t.TempDir(), "masked.csv")
	reviewReport(t, m, "tag", path)
	r := m.dialog.report
	dispatch(step(m, controlKey('y')))
	typeText(m, "e")
	checkFrame(t, m, 32, 12)
	screen := checkFrame(t, m, 105, 38)
	for _, want := range []string{"required: email + tag", "Suggested masks", `#3 "telefone" · phone`, `#4 "telefone" · phone`, `#5 "note [PII]" · annotation`} {
		if !strings.Contains(screen, want) || strings.Contains(screen, "private-") || strings.Contains(screen, `#1 "email"`) {
			t.Fatalf("missing or unsafe review field %s", want)
		}
	}
	typeText(m, "a")
	if r.stage != reviewingPreview || r.sample.Data != nil || m.dialog.cancel != nil || !strings.Contains(strings.Join(m.dialog.lines, " "), "required: email + tag, telefone, note [PII]") {
		t.Fatal("acceptance must require explicit preview confirmation and keep existing masks")
	}
	noReportFiles(t, path)
	dispatch(step(m, controlKey('y')))
	if r.stage != reportSample || !slices.Equal(r.sample.Data.Rows[0], []string{"[REDACTED]", "[REDACTED]", "[REDACTED]", "", "[REDACTED]"}) || !r.sample.Data.IsNull(0, 3) {
		t.Fatal("preview lost the combined masks or NULL")
	}
	typeText(m, "e")
	if strings.Contains(strings.Join(m.dialog.lines, " "), "Suggested masks") {
		t.Fatal("suggested an already masked column")
	}
	noReportFiles(t, path)
	dispatch(step(m, controlKey('y')))
	data, err := os.ReadFile(path)
	if err != nil || strings.Contains(string(data), "private-") || strings.Count(string(data), "[REDACTED]") != 4 ||
		!strings.Contains(strings.Join(m.dialog.lines, " "), "Masked columns  #1, #2, #3, #4, #5") {
		t.Fatal("saved report differs from mask preview", err)
	}
}

func TestMaskSuggestionsCoverSQLRerun(t *testing.T) {
	m, dispatch, _ := sqlExportApp(t)
	dispatch(startSQL(t, m, "SELECT id, label AS email FROM items ORDER BY id"))
	path := filepath.Join(t.TempDir(), "masked.json")
	reviewSQLExport(t, m, path)
	dispatch(step(m, tea.KeyPressMsg{Code: 'a'}))
	if !slices.Equal(m.dialog.export.masked, []bool{false, true}) {
		t.Fatal("suggestions lost the rerun field positions")
	}
	noReportFiles(t, path)
	dispatch(step(m, controlKey('y')))
	raw, err := os.ReadFile(path)
	if err != nil || strings.Contains(string(raw), "private") ||
		strings.Count(string(raw), "[REDACTED]") != 1024 {
		t.Fatal("expected every non-NULL email masked, including rows beyond the snapshot", err)
	}
}
