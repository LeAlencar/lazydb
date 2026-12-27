package export

import (
	"encoding/csv"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/lealencar/lazydb/internal/db"
)

func exported(t *testing.T, format string, result *db.QueryResult) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "page 1."+format)
	if err := Write(path, format, result); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0 {
		t.Fatalf("export is public: %v", info.Mode())
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestRawValuesAndNulls(t *testing.T) {
	result := &db.QueryResult{
		Columns: []string{"n", "n", "a", "b", "c", "d"},
		Rows:    [][]string{{"not exported", "NULL", "", `\N`, "091.2300", "a,\"\nβ "}},
		Nulls:   [][]bool{{true}}, Truncated: true,
	}
	want := `{"columns":["n","n","a","b","c","d"],"row_count":1,"rows":[[null,"NULL","","\\N","091.2300","a,\"\nβ "]],"truncated":true}` + "\n"
	if got := exported(t, "json", result); got != want {
		t.Fatalf("JSON: %q", got)
	}

	data := exported(t, "csv", result)
	if !strings.Contains(data, `\N,"NULL","","\N",`) {
		t.Fatalf("NULL or literal marker collision: %q", data)
	}
	got, err := csv.NewReader(strings.NewReader(data)).ReadAll()
	if err != nil || !reflect.DeepEqual(got, [][]string{result.Columns, {`\N`, "NULL", "", `\N`, "091.2300", "a,\"\nβ "}}) {
		t.Fatalf("CSV: %q, %v", got, err)
	}
	if result.Rows[0][0] != "not exported" || !result.IsNull(0, 0) {
		t.Fatal("export modified the result")
	}
}

func TestMarkdownEscaping(t *testing.T) {
	result := &db.QueryResult{
		Columns: []string{"a|b", "x", "x", "y"},
		Rows:    [][]string{{"ignored", "NULL", "", "\\| *NULL* _~`[x](y)<br>&\r\nβ\t"}},
		Nulls:   [][]bool{{true}}, Truncated: true,
	}
	want := "| a\\|b | x | x | y |\n" +
		"| --- | --- | --- | --- |\n" +
		"| *NULL* | NULL |  | \\\\\\| \\*NULL\\* \\_\\~\\`\\[x\\](y)&lt;br&gt;&amp;&#13;<br>β&#9; |\n" +
		"\n**Truncated.** More rows were available.\n"
	if got := exported(t, "markdown", result); got != want {
		t.Fatalf("Markdown: %q", got)
	}
}

func TestHTMLSnapshot(t *testing.T) {
	result := &db.QueryResult{
		Columns: []string{"</th><script>", "n", "n", "n"},
		Rows:    [][]string{{"a<&\"'\nβ", "ignored", "NULL", ""}},
		Nulls:   [][]bool{{false, true}}, Truncated: true,
	}
	got := exported(t, "html", result)
	for _, want := range []string{
		"<title>Query results</title>", `scope="col"`, "&lt;/th&gt;&lt;script&gt;",
		"a&lt;&amp;&#34;&#39;\nβ", `class="null">SQL NULL</span>`, ">NULL</td>", "></td>",
		"1 row</span>", "4 columns", "Truncated", "</html>",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("HTML missing %q", want)
		}
	}
	if strings.Contains(got, "<script>") || strings.Contains(got, "ignored") {
		t.Error("HTML included markup or a masked value")
	}
}

type failedWriter struct{}

func (failedWriter) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }

func TestWriteFailures(t *testing.T) {
	result := &db.QueryResult{Columns: []string{"a"}, Rows: [][]string{{"1"}}}
	g := Grid{Source: result, Fields: []Field{{Index: 0}}}
	for _, format := range []string{"csv", "json", "markdown", "html"} {
		if _, err := g.writeTo(t.Context(), failedWriter{}, format); !errors.Is(err, io.ErrClosedPipe) {
			t.Errorf("%s: expected write failure, got %v", format, err)
		}
	}
}

func TestEmptyResult(t *testing.T) {
	result := &db.QueryResult{Columns: []string{"a"}}
	for format, want := range map[string]string{
		"json":     `{"columns":["a"],"row_count":0,"rows":[],"truncated":false}` + "\n",
		"csv":      "\"a\"\n",
		"markdown": "| a |\n| --- |\n",
	} {
		if got := exported(t, format, result); got != want {
			t.Errorf("empty %s: %q", format, got)
		}
	}
	result.Rows = [][]string{{""}}
	if got := exported(t, "csv", result); got != "\"a\"\n\"\"\n" {
		t.Fatal("blank row lost")
	}
}

func TestProtectExistingFiles(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "saved")
	if err := os.WriteFile(path, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	result := &db.QueryResult{Columns: []string{"a"}}
	for _, format := range []string{"csv", "json", "markdown", "html"} {
		if err := Write(path, format, result); !errors.Is(err, fs.ErrExist) {
			t.Errorf("%s: expected file exists, got %v", format, err)
		}
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != "keep" {
		t.Fatalf("original changed: %q, %v", got, err)
	}
	link := filepath.Join(dir, "link")
	target := filepath.Join(dir, "missing")
	if err := os.Symlink(target, link); err == nil {
		if err := Write(link, "json", result); err == nil {
			t.Fatal("followed a dangling symlink")
		}
		if _, err := os.Stat(target); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("unexpected symlink target: %v", err)
		}
	}
}

func TestFailedExportLeavesNoFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bad")
	for _, tc := range []struct {
		format string
		result *db.QueryResult
	}{
		{"csv", nil},
		{"json", &db.QueryResult{Command: "UPDATE 1"}},
		{"pdf", &db.QueryResult{Columns: []string{"a"}}},
		{"csv", &db.QueryResult{Columns: []string{"a"}, Rows: [][]string{{"a", "b"}}}},
		{"json", &db.QueryResult{Columns: []string{"a"}, Rows: [][]string{{"\xff"}}}},
		{"html", &db.QueryResult{Columns: []string{"\xff"}}},
		{"html", &db.QueryResult{Columns: []string{"a"}, Rows: [][]string{{"\xff"}}}},
	} {
		if err := Write(path, tc.format, tc.result); err == nil {
			t.Errorf("accepted invalid %s export", tc.format)
		}
		if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("partial file: %v", err)
		}
	}
}
