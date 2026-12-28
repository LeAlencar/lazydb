package export

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lealencar/lazydb/internal/db"
)

func TestReportLocaleOnlyFormatsHintedHTMLCells(t *testing.T) {
	dir := t.TempDir()
	path := themeFile(t, dir, "theme.json", `{
		"version":1, "language":"pt-BR", "currency":"BRL",
		"columns":{"Dia":"date","Preço":"currency","Quantidade":"number","hidden":"currency","<label>":"date"}
	}`)
	theme, err := LoadReportTheme(path)
	if err != nil {
		t.Fatal(err)
	}
	data := &db.QueryResult{
		Columns: []string{"Dia", "Preço", "Preço", "Quantidade", "hidden", "ID", "dia", "<label>"},
		Rows: [][]string{
			{"2024-02-29", "-9007199254740993.0100", "1000", "123456.7890", "9876", "001234", "2024-02-29", "<script>"},
			{"2023-02-29", "", "NULL", "1e3", "", "1234.56", "2024-12-31", "2024-05-01T23:30:00.003-03:00"},
		},
		Nulls:     [][]bool{nil, {false, true, false, false, true}},
		Truncated: true,
	}
	before := slices.Clone(data.Rows[0])
	mask, err := ParseMask([]string{"hidden"})
	if err != nil {
		t.Fatal(err)
	}
	opts := Options{HTML: filepath.Join(dir, "preview.html"), CSV: filepath.Join(dir, "raw.csv"), Theme: theme, Mask: mask}
	got, err := Snapshot(t.Context(), data, opts)
	if err != nil || !got.Truncated || got.RowCount != 2 || !slices.Equal(got.Metadata.MaskedColumns, []int{4}) {
		t.Fatal(got, err)
	}
	page := readReport(t, opts.HTML)
	for _, want := range []string{
		`<html lang="pt-BR">`, "<title>Resultados da consulta</title>", `aria-label="Linhas do resultado"`,
		"2 linhas", "8 colunas", "Resultado truncado.", "29/02/2024", "-R$ 9.007.199.254.740.993,0100",
		"R$ 1.000,00", "123.456,7890", "[REDACTED]", ">001234<", ">2024-02-29<", "&lt;label&gt;", "&lt;script&gt;",
		">2023-02-29<", ">NULL<", ">1e3<", ">1234.56<", "01/05/2024T23:30:00.003-03:00",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("missing %q", want)
		}
	}
	if strings.Contains(page, "9876") || strings.Contains(page, "9.876") || strings.Contains(page, "<script>") || strings.Count(page, "SQL NULL") != 2 {
		t.Fatal("unexpected unmasked value, markup or NULLs")
	}
	if !slices.Equal(data.Rows[0], before) {
		t.Fatal("changed original cells")
	}
	plain := Options{CSV: filepath.Join(dir, "plain.csv"), Mask: mask}
	if _, err := Snapshot(t.Context(), data, plain); err != nil || readReport(t, plain.CSV) != readReport(t, opts.CSV) {
		t.Fatal("HTML changed CSV", err)
	}
}

func TestReportLocaleFormatsAndInvalidCells(t *testing.T) {
	dir := t.TempDir()
	file := themeFile(t, dir, "theme.json", `{
		"version":1,"language":"en-US","date_format":"DD/MM/YYYY","number_format":"1.234,56",
		"currency":"JPY","columns":{"amount":"currency","day":"date","count":"number"}
	}`)
	theme, err := LoadReportTheme(file)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ label, raw, want string }{
		{"day", "2026-07-15", "15/07/2026"}, {"amount", "100000", "JPY 100.000"},
		{"amount", "123.400", "JPY 123,400"}, {"count", "+9999", "+9.999"},
		{"amount", "", ""}, {"amount", "1,200.00", "1,200.00"}, {"day", "2025-02-29", "2025-02-29"},
		{"count", "0.1.2", "0.1.2"}, {"count", " 12", " 12"}, {"count", "-.", "-."},
		{"count", "1234.", "1234."}, {"amount", "[REDACTED]", "[REDACTED]"},
	} {
		if got := theme.locale.display(tc.label, tc.raw); got != tc.want {
			t.Errorf("format %q: %q, want %q", tc.raw, got, tc.want)
		}
	}
}

func TestReportLocaleRejectsMalformedDefinitions(t *testing.T) {
	dir := t.TempDir()
	for _, field := range []string{
		`"language":"private"`, `"language":"en-US","language":"pt-BR"`, `"date_format":"private"`,
		`"number_format":"private"`, `"currency":"private"`, `"currency":"usd"`, `"currency":"XXX"`,
		`"columns":null`, `"columns":[]`, `"columns":{},"columns":{}`, `"columns":{"private":"currency"}`,
		`"columns":{"private":"number","priv\u0061te":"date"}`, `"columns":{"private":null}`,
		`"columns":{"private":{}}`, `"columns":{"private":"money"}`, `"columns":{"\n":"date"}`,
	} {
		path := themeFile(t, dir, "theme.json", `{"version":1,`+field+"}")
		if _, err := LoadReportTheme(path); err == nil || strings.Contains(err.Error(), "private") {
			t.Errorf("accepted or disclosed malformed field %s: %v", field, err)
		}
	}
}
