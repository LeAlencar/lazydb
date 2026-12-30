package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Both clients use the sales alias and the same template. Only North's
// profile requires the email mask. Run in the harness child's private home.
func prepareReportExportTerminal(t *testing.T) {
	t.Helper()
	const profiles = `{
		"connections": [
			{"name":"other","driver":"sqlite","database":"other.db"},
			{"name":"shop","driver":"sqlite","database":"shop.db","required_report_masks":{"orders":["email"]}}
		],
		"clients": [
			{"name":"South","profiles":["other"],"aliases":{"sales":"other"},"reports":[{"name":"orders","label":"Archive"}]},
			{"name":"North","profiles":["shop"],"aliases":{"sales":"shop"},"reports":[{"name":"orders","label":"Café orders"}]}
		]
	}`
	const report = `WITH orders(id, city) AS (VALUES
		(1,'Belém'), (2,'Belém'), (3,'Belém'), (4,'Belém'),
		(5,'Belém'), (6,'Belém'), (7,'Belém'), (8,'Recife'))
	SELECT id, city, 'private-mail-' || id AS email, 'private-note-' || id AS memo
	FROM orders WHERE id >= {{first:int}} AND city = {{city:text}} ORDER BY id`
	for _, dir := range []string{"lazydb", "lazydb/reports", "out"} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	for path, data := range map[string]string{
		"lazydb/config.json": profiles, "lazydb/reports/orders.sql": report,
		"shop.db": "", "other.db": "", "draft.sql": "SELECT 42",
	} {
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestReportExportTerminal(t *testing.T) {
	if os.Getenv("LAZYDB_TEST_PTY") == "1" {
		prepareReportExportTerminal(t)
	}
	p := startTerminal(t, "--conn", "North/sales", "draft", "-f", "draft.sql")
	out := filepath.Join(p.cmd.Dir, "out")
	expectEmpty := func() {
		t.Helper()
		if files, err := os.ReadDir(out); err != nil || len(files) != 0 {
			t.Fatalf("expected empty export directory, got %d entries (error %v)", len(files), err)
		}
	}
	expect := func(cues ...string) {
		t.Helper()
		p.expect(append(cues, "North / shop")...)
		if frame := p.screen.String(); strings.Contains(frame, "private-") || strings.Contains(frame, "South") {
			t.Fatal("exposed an unmasked value or another client")
		}
	}
	center := func() {
		t.Helper()
		expect("[Templates]", "/ caf", "› Café orders", "Template orders · required masks 1", "enter review")
	}
	expect("› SQL *Draft 1", "SELECT 42", "F5 or ctrl+enter")
	p.send("\x0breport center")
	expect("› Report Center", "Browse local outcomes")
	p.send("\rcaf")
	center()

	const masks = "Masks required: email + memo"
	review := func() {
		t.Helper()
		p.send("\r")
		expect("Saved report orders", "first (int)", "1/5", "> required", "Ctrl+P review sample")
		p.send("2\t")
		expect("first (int) 2", "city (text)", "2/5", "> required")
		p.resize(32, 12)
		expect("city (text)", "^P review", "> required")
		p.send("Belém")
		expect("city (text)", "> Belém", "^P review")
		p.resize(80, 24)
		expect("city (text)", "2/5", "> Belém", "Ctrl+P review sample")
		p.send("\tmemo")
		expect("city (text) Belém", "Masks", "3/5", "> memo")
		p.send("\tout/orders.csv")
		expect("Masks memo", "CSV", "4/5", "> out/orders.csv")
		p.send("\x10") // Ctrl+P opens the review before any read.
		expect("Preview report?", masks, "Read up to 5 rows · no files", `first (int) "2"`, `city (text) "Belém"`, "^Y preview")
		p.send("\x19")
		expect("Sample orders", masks, "5/5 rows · truncated", "row 1/5", "› 2 Belém [REDACTED] [REDACTED]", "6 Belém [REDACTED] [REDACTED]", "e export")
		p.send("\r")
		expect("enter return to grid", "email │ [REDACTED]", "memo │ [REDACTED]")
		p.send("\r")
		expect("row 1/5", "e export", "enter record")
		p.send("e")
		expect("Export all rows?", masks, "Sample 5 rows shown · truncated", "ALL matching rows", `New CSV "out/orders.csv"`, "^Y export")
		expectEmpty()
	}

	review()
	p.send("\x1b")
	center()
	expectEmpty()

	review()
	p.send("\x19") // Only this Ctrl+Y approves a write.
	expect("Report exported", masks, "6 rows · all matching rows", "Masked columns #3, #4", "out/orders.csv", "esc close")
	p.send("\x1b")
	center()
	p.send("\x1b")
	expect("› SQL *Draft 1", "SELECT 42", "F5 or ctrl+enter")
	p.send(" + 1")
	expect("› SQL *Draft 1", "SELECT 42 + 1")
	p.quit()

	files, err := os.ReadDir(out)
	if err != nil || len(files) != 1 || files[0].Name() != "orders.csv" {
		t.Fatalf("expected only orders.csv, got %d entries (error %v)", len(files), err)
	}
	info, err := files[0].Info()
	if err != nil || info.Mode() != 0600 {
		t.Fatal("expected a private regular CSV", err)
	}
	want := "\"id\",\"city\",\"email\",\"memo\"\n"
	for id := 2; id <= 7; id++ {
		want += fmt.Sprintf("\"%d\",\"Belém\",\"[REDACTED]\",\"[REDACTED]\"\n", id)
	}
	if data, err := os.ReadFile(filepath.Join(out, "orders.csv")); err != nil || string(data) != want {
		t.Fatalf("expected all six matching rows with both masks, read %d bytes (error %v)", len(data), err)
	}
}
