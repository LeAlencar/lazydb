package export

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lealencar/lazydb/internal/db"
)

func themeFile(t *testing.T, dir, name, content string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestReportThemeEscapingAndDefaults(t *testing.T) {
	dir := t.TempDir()
	title := strings.Repeat("São東京🏔️", 200)
	path := themeFile(t, dir, "theme.json", `{
		"version":1, "brand":"Harbor & Field", "title":"`+title+` & Co",
		"subtitle":"O'Neil \"East\"", "footer":"{{.Profile}} & ${HOME}"
	}`)
	theme, err := LoadReportTheme(path)
	if err != nil {
		t.Fatal(err)
	}
	data := &db.QueryResult{Columns: []string{"</th>"}, Rows: [][]string{{"<script>"}}, Truncated: true}
	opts := Options{HTML: filepath.Join(dir, "page.html"), Theme: theme}
	if _, err := Snapshot(t.Context(), data, opts); err != nil {
		t.Fatal(err)
	}
	page := readReport(t, opts.HTML)
	if strings.Count(page, title+" &amp; Co") != 2 {
		t.Fatal("long Unicode title missing from document title or heading")
	}
	for _, want := range []string{
		"Harbor &amp; Field", "O&#39;Neil &#34;East&#34;", "{{.Profile}} &amp; ${HOME}",
		"&lt;/th&gt;", "&lt;script&gt;", "Truncated.", "overflow-wrap: anywhere",
		"--primary: #183943", "--accent: #0d8273", "default-src 'none'", "@media print", "table-header-group",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("missing %q", want)
		}
	}
	for _, unwanted := range []string{"lazydb report", "<script", "<link", "img-src", "<img", "url(", dir} {
		if strings.Contains(page, unwanted) {
			t.Errorf("unexpected %q", unwanted)
		}
	}

	plain := filepath.Join(dir, "plain.html")
	if _, err := Snapshot(t.Context(), data, Options{HTML: plain}); err != nil {
		t.Fatal(err)
	}
	page = readReport(t, plain)
	if !strings.Contains(page, `<p class="brand">lazydb report</p>`) || !strings.Contains(page, "<title>Query results</title>") ||
		!strings.Contains(page, "<style>\n"+reportCSS+"</style>") || strings.Contains(page, "<footer") || strings.Contains(page, "img-src") {
		t.Fatal("unbranded output changed")
	}
}

func TestReportThemeHeaderContrast(t *testing.T) {
	dir := t.TempDir()
	// #767676 and #777777 straddle the 4.5:1 cutoff for white labels.
	for primary, want := range map[string]string{
		"#ffffff": "#000000", "#000000": "#ffffff", "#767676": "#ffffff", "#777777": "#000000",
		"#00FF00": "#000000", "#0000FF": "#ffffff", "#FF0000": "#000000",
	} {
		path := themeFile(t, dir, "theme.json", `{"version":1,"primary":"`+primary+`","accent":"#FFFFFF"}`)
		theme, err := LoadReportTheme(path)
		if err != nil || theme.onPrimary != want {
			t.Errorf("expected %s text on %s, got %+v, %v", want, primary, theme, err)
		}
	}
}

func TestReportThemeRejectsInvalidValues(t *testing.T) {
	dir := t.TempDir()
	for _, input := range []string{
		"", "null", "[]", "{}", `{"version":1}{}`, `{"version":"1"}`, `{"version":2}`,
		`{"version":1,"version":1}`, `{"version":1,"title":"a","tit\u006ce":"b"}`,
		`{"version":1,"Title":"case"}`, `{"version":1,"connection":"private"}`, `{"version":1,"css":"@import url(private)"}`,
		`{"version":1,"brand":null}`, `{"version":1,"title":"  "}`, `{"version":1,"footer":"\u001b"}`,
		`{"version":1,"brand":"<img>"}`, `{"version":1,"subtitle":"\u003cscript>"}`,
		`{"version":1,"primary":"#fff"}`, `{"version":1,"accent":"#FFFFFF;url(private)"}`,
		`{"version":1,"title":"` + "\xff" + `"}`, `{"version":1}` + strings.Repeat(" ", MaxReportThemeBytes),
	} {
		path := themeFile(t, dir, "theme.json", input)
		if _, err := LoadReportTheme(path); err == nil || strings.Contains(err.Error(), "private") {
			t.Errorf("invalid theme (%d bytes) gave %v", len(input), err)
		}
	}
}

func TestReportThemeLogo(t *testing.T) {
	dir := t.TempDir()
	encode := func(w, h int) string {
		t.Helper()
		var buf bytes.Buffer
		if err := png.Encode(&buf, image.NewNRGBA(image.Rect(0, 0, w, h))); err != nil {
			t.Fatal(err)
		}
		return buf.String()
	}
	logo := encode(8, 4)
	asset := themeFile(t, dir, "local.png", logo+"private metadata")
	load := func(name string) (*ReportTheme, error) {
		path := themeFile(t, dir, "theme.json", fmt.Sprintf(`{"version":1,"logo":%q}`, name))
		return LoadReportTheme(path)
	}
	theme, err := load("local.png")
	if err != nil {
		t.Fatal(err)
	}
	clean, err := base64.StdEncoding.DecodeString(theme.logoPNG)
	if err != nil || bytes.Contains(clean, []byte("private")) || len(clean) > MaxLogoBytes {
		t.Fatal("expected only re-encoded pixels")
	}
	if cfg, err := png.DecodeConfig(bytes.NewReader(clean)); err != nil || cfg.Width != 8 || cfg.Height != 4 {
		t.Fatal("invalid embedded logo", err)
	}
	themeFile(t, dir, "large.png", logo+strings.Repeat(" ", MaxLogoBytes))
	themeFile(t, dir, "wide.png", encode(MaxLogoSide+1, 1))
	themeFile(t, dir, "tall.png", encode(1, MaxLogoSide+1))
	themeFile(t, dir, "cut.png", logo[:len(logo)-12])
	themeFile(t, dir, "svg.png", "<svg><script/></svg>")
	for _, name := range []string{
		"large.png", "wide.png", "tall.png", "cut.png", "svg.png", "missing.png", ".", asset,
		"../local.png", `..\local.png`, "file:///local.png", "data:image/png;base64,AA", "https://private/local.png",
	} {
		if _, err := load(name); err == nil || strings.Contains(err.Error(), "private") {
			t.Errorf("unexpected result for %q: %v", name, err)
		}
	}
	if err := os.Symlink(asset, filepath.Join(dir, "link.png")); err == nil {
		if _, err := load("link.png"); err == nil {
			t.Fatal("accepted symlink as logo")
		}
	}
}
