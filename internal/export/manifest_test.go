package export

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/lealencar/lazydb/internal/testutil"
)

func TestDeliveryManifestFormats(t *testing.T) {
	dir := testutil.RealTempDir(t)
	mask, err := ParseMask([]string{"private_label, private_other"})
	if err != nil {
		t.Fatal(err)
	}
	opts := Options{CSV: filepath.Join(dir, "São Paulo"), HTML: filepath.Join(dir, "report.html"),
		PDF: filepath.Join(dir, "report.pdf"), XLSX: filepath.Join(dir, "book.xlsx"),
		Parquet: filepath.Join(dir, "data.parquet"), Manifest: filepath.Join(dir, "delivery.json"),
		Mask: mask, Title: "private_title"}
	sql := "SELECT id, 'private_cell' AS private_label, NULL AS private_other FROM orders ORDER BY id"
	result, err := Report(t.Context(), demoBackend(t), sql, opts)
	if err != nil || result.Manifest != opts.Manifest || len(result.Files) != 5 {
		t.Fatal(result, err)
	}
	raw := readReport(t, opts.Manifest)
	if strings.Contains(raw, dir) || strings.Contains(raw, "private_") || strings.Contains(raw, "SELECT") {
		t.Fatal("manifest contains private input")
	}
	got, err := VerifyManifest(t.Context(), opts.Manifest, nil, []int{1, 2})
	if err != nil || !got.OK || !got.Observed.OK || len(got.MissingMasks) != 0 {
		t.Fatal(got, err)
	}
	m := got.Declared
	if m.Version != 1 || m.RowCount != 7 || m.ColumnCount != 3 || m.Completeness != "complete" ||
		!slices.Equal(m.MaskedColumns, []int{1, 2}) || len(m.Files) != 5 {
		t.Fatal(m)
	}
	for i, format := range []string{"csv", "pdf", "html", "xlsx", "parquet"} {
		path := result.Files[i]
		data := readReport(t, path)
		sum := sha256.Sum256([]byte(data))
		want := ManifestFile{Name: filepath.Base(path), Format: format, Size: int64(len(data)), SHA256: hex.EncodeToString(sum[:])}
		if m.Files[i] != want || got.Observed.Files[i] != (FileCheck{Name: want.Name, Status: "match"}) {
			t.Fatal(format, m.Files[i])
		}
	}
}

func TestDeliveryEmptyDuplicateColumns(t *testing.T) {
	dir := testutil.RealTempDir(t)
	opts := Options{CSV: filepath.Join(dir, "rows.csv"), Manifest: filepath.Join(dir, "manifest.json"),
		Mask: Mask{}.WithRequired([]string{"label"})}
	if _, err := Report(t.Context(), demoBackend(t), "SELECT id AS label, NULL AS label FROM orders WHERE 0", opts); err != nil {
		t.Fatal(err)
	}
	result, err := VerifyManifest(t.Context(), opts.Manifest, nil, []int{0, 1})
	if err != nil || !result.OK || result.Declared.RowCount != 0 || !slices.Equal(result.Declared.MaskedColumns, []int{0, 1}) {
		t.Fatal(result, err)
	}
}

func TestDeliveryManifestRollback(t *testing.T) {
	b := demoBackend(t)
	for _, fault := range []string{"cancel", "query", "existing manifest", "existing output", "replace output", "replace manifest", "replace directory"} {
		t.Run(fault, func(t *testing.T) {
			if runtime.GOOS == "windows" && strings.HasPrefix(fault, "replace") {
				t.Skip("renaming open files is platform dependent")
			}
			dir := filepath.Join(testutil.RealTempDir(t), "export")
			if err := os.Mkdir(dir, 0700); err != nil {
				t.Fatal(err)
			}
			opts := Options{CSV: filepath.Join(dir, "rows.csv"), HTML: filepath.Join(dir, "page.html"), Manifest: filepath.Join(dir, "manifest.json")}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			sql := "SELECT id FROM orders"
			keep := ""
			write := func(path string) {
				t.Helper()
				if err := os.WriteFile(path, []byte("keep"), 0600); err != nil {
					t.Fatal(err)
				}
				keep = path
			}
			switch fault {
			case "query":
				sql = "SELECT * FROM absent"
			case "existing manifest":
				write(opts.Manifest)
			case "existing output":
				write(opts.HTML)
			default:
				opts.Progress = func(int) {
					if readReport(t, opts.Manifest) != "" {
						t.Fatal("manifest published before export completed")
					}
					switch fault {
					case "cancel":
						cancel()
					case "replace directory":
						if err := os.Rename(dir, dir+"-old"); err != nil || os.Mkdir(dir, 0700) != nil {
							t.Fatal("could not replace the directory")
						}
						write(opts.CSV)
					default:
						path := opts.CSV
						if fault == "replace manifest" {
							path = opts.Manifest
						}
						if err := os.Remove(path); err != nil {
							t.Fatal(err)
						}
						write(path)
					}
				}
			}
			result, err := Report(ctx, b, sql, opts)
			if err == nil || len(result.Files) != 0 || result.Manifest != "" || result.Metadata != nil {
				t.Fatal("unexpected successful receipt", result, err)
			}
			if fault == "cancel" && !errors.Is(err, context.Canceled) || strings.HasPrefix(fault, "existing") && !errors.Is(err, os.ErrExist) {
				t.Fatal(err)
			}
			if fault == "replace directory" {
				if files, err := os.ReadDir(dir + "-old"); err != nil || len(files) != 0 {
					t.Fatal("left partial files in old directory")
				}
			}
			want := 0
			if keep != "" {
				want = 1
				if readReport(t, keep) != "keep" {
					t.Fatal("removed or modified unrelated file")
				}
			}
			if files, err := os.ReadDir(dir); err != nil || len(files) != want {
				t.Fatal("unexpected partial files", files, err)
			}
		})
	}
}

func TestRejectMalformedDelivery(t *testing.T) {
	dir := testutil.RealTempDir(t)
	path := filepath.Join(dir, "manifest.json")
	valid := Manifest{Version: 1, RowCount: 10, ColumnCount: 3, Completeness: "complete", MaskedColumns: []int{0, 2},
		Files: []ManifestFile{{"rows.csv", "csv", 1, strings.Repeat("a", 64)}, {"rows.html", "html", 5, strings.Repeat("b", 64)}}}
	body, err := json.Marshal(valid)
	if err != nil {
		t.Fatal(err)
	}
	original := string(body) + "\n"
	bad := []string{"", original[:len(original)/2], original + "{}\n", strings.Repeat("x", maxManifestBytes+1)}
	for _, pair := range [][2]string{
		{`"version":1`, `"version":2`}, {`"version":1`, `"version":1,"version":1`},
		{`"row_count":10,`, ""}, {`"row_count":10`, `"row_count":null`}, {`"row_count":10`, `"row_count":-1`},
		{`"size":1`, `"size":0`}, {`"size":1`, `"size":1,"Size":1`}, {`"name":`, `"sql":"private","name":`},
		{"complete", "invalid"}, {"[0,2]", "[2,0]"}, {"[0,2]", "[-1]"}, {"[0,2]", "[3]"}, {"[0,2]", "[2,2]"}, {"[0,2]", "null"},
		{"rows.csv", "rows.html"}, {"rows.csv", "ROWS.HTML"}, {"rows.csv", "manifest.json"},
		{"rows.csv", "../escape"}, {"rows.csv", "dir/rows.csv"}, {"rows.csv", "/absolute"}, {"rows.csv", `..\\escape`},
		{"rows.csv", "disk:stream"}, {"rows.csv", `row\u001b`}, {`"csv"`, `"html"`}, {`"csv"`, `"xlsx2"`},
		{strings.Repeat("a", 64), "abc"}, {"aaa", "gxx"},
	} {
		bad = append(bad, strings.Replace(original, pair[0], pair[1], 1))
	}
	for i, invalid := range bad {
		if invalid == original || os.WriteFile(path, []byte(invalid), 0600) != nil {
			t.Fatalf("invalid fixture %d", i)
		}
		if _, err := VerifyManifest(t.Context(), path, nil, nil); !errors.Is(err, errInvalidManifest) {
			t.Fatalf("case %d accepted, err %v", i, err)
		}
	}
}

func TestVerifyDeliveryRejectsLinksAndReplacements(t *testing.T) {
	dir := testutil.RealTempDir(t)
	opts := Options{Manifest: filepath.Join(dir, "delivery.json"), CSV: filepath.Join(dir, "out.csv"), HTML: filepath.Join(dir, "out.html")}
	if _, err := Report(t.Context(), demoBackend(t), "SELECT 1", opts); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(opts.HTML); err != nil || os.Link(opts.CSV, opts.HTML) != nil {
		t.Skip("hard links unavailable")
	}
	got, err := VerifyManifest(t.Context(), opts.Manifest, nil, nil)
	if err != nil || got.OK || got.Observed.Files[1].Status != "unsafe" {
		t.Fatal("accepted a duplicate file", got, err)
	}
	if runtime.GOOS == "windows" {
		return
	}
	moved := filepath.Join(testutil.RealTempDir(t), "other")
	if err := os.Rename(opts.CSV, moved); err != nil || os.Symlink(moved, opts.CSV) != nil {
		t.Fatal("cannot set up link")
	}
	if got, err := VerifyManifest(t.Context(), opts.Manifest, nil, nil); err != nil || got.OK || got.Observed.Files[0].Status != "unsafe" {
		t.Fatal("followed symlink", got, err)
	}
	link := filepath.Join(testutil.RealTempDir(t), "link")
	if os.Symlink(dir, link) != nil || os.Symlink(opts.Manifest, link+".json") != nil || os.Mkdir(filepath.Join(dir, "nested"), 0700) != nil {
		t.Fatal("cannot set up link")
	}
	if _, err := Report(t.Context(), nil, "SELECT 1", Options{
		CSV: filepath.Join(link, "nested", "out"), Manifest: filepath.Join(link, "nested", "manifest"),
	}); !errors.Is(err, errManifestPaths) {
		t.Fatal("followed a link to the output directory", err)
	}
	for _, path := range []string{link + ".json", filepath.Join(link, "delivery.json")} {
		if _, err := VerifyManifest(t.Context(), path, nil, nil); err == nil {
			t.Fatal("accepted symlink", path)
		}
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	r := deliveryReader{root: root, files: map[string]os.FileInfo{}}
	f, status := r.open("out.html")
	if f == nil {
		t.Fatal(status)
	}
	defer f.Close()
	if !r.unchanged() || os.Remove(opts.HTML) != nil || os.WriteFile(opts.HTML, []byte("replacement"), 0600) != nil || r.unchanged() {
		t.Fatal("missed a replacement after opening")
	}
}

func TestVerifyDeliveryHashesEveryChunk(t *testing.T) {
	dir := testutil.RealTempDir(t)
	opts := Options{CSV: filepath.Join(dir, "rows.csv"), Manifest: filepath.Join(dir, "manifest.json")}
	if _, err := Report(t.Context(), demoBackend(t), "SELECT hex(zeroblob(200000))", opts); err != nil {
		t.Fatal(err)
	}
	data := []byte(readReport(t, opts.CSV))
	data[bytes.LastIndexByte(data, '0')] = '1'
	if err := os.WriteFile(opts.CSV, data, 0600); err != nil {
		t.Fatal(err)
	}
	got, err := VerifyManifest(t.Context(), opts.Manifest, nil, nil)
	if err != nil || got.OK || got.Observed.Files[0].Status != "changed" {
		t.Fatal(got, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := VerifyManifest(ctx, opts.Manifest, nil, nil); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
