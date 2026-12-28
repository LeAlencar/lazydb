package export

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/errcode"
)

func bundleFixture(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
}

func bundleSelection(t *testing.T, paths ...string) BundleOptions {
	t.Helper()
	s := Summary{Files: paths, RowCount: 1}
	s.finishMetadata(Metadata{Scope: queryResult, MaskedColumns: []int{}})
	raw, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	bundleFixture(t, "receipt.json", raw)
	return BundleOptions{Receipt: "receipt.json", ZIP: "delivery.zip", Include: paths}
}

func TestBundleInventory(t *testing.T) {
	t.Chdir(t.TempDir())
	const dir = "private_営業"
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	mask, err := ParseMask([]string{"email"})
	if err != nil {
		t.Fatal(err)
	}
	rows := &db.QueryResult{Columns: []string{"id", "email"}, Rows: [][]string{{"1", "private_value"}}}
	receipt, err := Snapshot(t.Context(), rows, Options{
		CSV: dir + "/São Paulo, março.CSV", PDF: dir + "/private.pdf", HTML: dir + "/注文.html",
		XLSX: dir + "/部.xlsx", Parquet: dir + "/private.parquet", Mask: mask, InputTruncationKnown: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.MarshalIndent(receipt, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	bundleFixture(t, "private.json", raw)
	bundleFixture(t, dir+"/other.csv", []byte("private_other_client"))
	opts := BundleOptions{Receipt: "private.json", ZIP: dir + "/entrega.zip", Include: receipt.Files}
	got, err := Bundle(t.Context(), opts)
	if err != nil || got.Version != 1 || got.RowCount != 1 || got.Truncated || !reflect.DeepEqual(got.Metadata, *receipt.Metadata) || len(got.Files) != 5 {
		t.Fatal(got, err)
	}
	if info, err := os.Stat(opts.ZIP); err != nil || runtime.GOOS != "windows" && info.Mode().Perm() != 0600 {
		t.Fatal("expected a private ZIP", err)
	}
	archive, err := zip.OpenReader(opts.ZIP)
	if err != nil {
		t.Fatal(err)
	}
	defer archive.Close()
	if len(archive.File) != 7 || archive.Comment != "" {
		t.Fatal("unexpected archive members or comment")
	}
	for i, f := range archive.File {
		r, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(r)
		r.Close()
		if err != nil || bytes.Contains(data, []byte("private")) || f.Comment != "" || len(f.Extra) != 0 || f.Mode().Perm() != 0600 {
			t.Fatal("unexpected private content or entry metadata", f.Name, err)
		}
		if i == 6 {
			var decoded BundleInventory
			if f.Name != "inventory.json" || json.Unmarshal(data, &decoded) != nil || !reflect.DeepEqual(decoded, got) {
				t.Fatal("wrong inventory")
			}
			continue
		}
		entry := got.Summary
		if i < 5 {
			entry = got.Files[i]
			source, err := os.ReadFile(opts.Include[i])
			format := []string{"csv", "pdf", "html", "xlsx", "parquet"}[i]
			if err != nil || !bytes.Equal(data, source) || entry.Format != format || f.Name != "report."+format {
				t.Fatal("changed file or wrong name", f.Name, err)
			}
		} else if f.Name != "summary.txt" || string(data) != got.SummaryText() || !strings.Contains(string(data), "1 row per file") ||
			!strings.Contains(string(data), "counting from 1)  2") || !strings.Contains(string(data), "Import as text") {
			t.Fatal("wrong summary", string(data))
		}
		if entry.Name != f.Name || entry.SizeBytes != int64(len(data)) || entry.SHA256 != fmt.Sprintf("%x", sha256.Sum256(data)) {
			t.Fatal("entry does not match size or checksum", entry)
		}
	}
}

func TestBundleSelection(t *testing.T) {
	t.Chdir(t.TempDir())
	const path = "private.csv"
	bundleFixture(t, path, []byte("reviewed"))
	bundleFixture(t, "client.csv", []byte("another client"))
	bundleFixture(t, "private.sql", []byte("SELECT 1"))
	if err := os.Mkdir("dir", 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir("dir.pdf", 0700); err != nil {
		t.Fatal(err)
	}
	bundleFixture(t, "dir/private.CSV", []byte("collision"))
	for _, paths := range [][]string{
		{path, path}, {path, "dir/private.CSV"}, {path, "missing.pdf"},
		{"dir/../private.csv"}, {`dir\..\private.csv`}, {"https://private.example/file.csv"},
		{"//private/share.csv"}, {"private.sql"}, {"dir.pdf"},
	} {
		opts := bundleSelection(t, paths...)
		if _, err := Bundle(t.Context(), opts); err == nil || strings.Contains(err.Error(), "private") {
			t.Fatal("accepted or disclosed bad selection", paths, err)
		}
	}
	opts := bundleSelection(t, path, "missing.pdf")
	opts.Include = []string{"client.csv"}
	if _, err := Bundle(t.Context(), opts); err == nil {
		t.Fatal("accepted a file outside this receipt")
	}
	opts.Include = []string{path}
	opts.Receipt = "private-missing.json"
	if _, err := Bundle(t.Context(), opts); err == nil || strings.Contains(err.Error(), "private") {
		t.Fatal("accepted or disclosed missing receipt", err)
	}
	opts.Receipt = "receipt.json"
	opts.ZIP = "dir/../delivery.zip"
	if _, err := Bundle(t.Context(), opts); err == nil {
		t.Fatal("accepted destination traversal")
	}
	opts.ZIP = "delivery.zip"
	got, err := Bundle(t.Context(), opts)
	if err != nil || len(got.Files) != 1 || got.Files[0].Name != "report.csv" {
		t.Fatal("an unselected file affected the bundle", err)
	}
	before, err := os.ReadFile(opts.ZIP)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Bundle(t.Context(), opts); errcode.Classify(err, errcode.Failed) != errcode.ExportConflict {
		t.Fatal("missing conflict", err)
	}
	if after, err := os.ReadFile(opts.ZIP); err != nil || !bytes.Equal(before, after) {
		t.Fatal("existing destination changed")
	}
}

func TestBundleSymlinks(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.Mkdir("real", 0700); err != nil {
		t.Fatal(err)
	}
	bundleFixture(t, "real/sales.csv", []byte("reviewed"))
	for link, target := range map[string]string{"link": "real", "link.csv": "real/sales.csv", "link.json": "receipt.json", "link.zip": "other.zip"} {
		if err := os.Symlink(target, link); err != nil {
			t.Skip(err)
		}
	}
	opts := bundleSelection(t, "real/sales.csv", "link/sales.csv", "link.csv")
	for _, test := range []struct{ receipt, selected, zip string }{
		{"receipt.json", "link/sales.csv", "delivery.zip"},
		{"receipt.json", "link.csv", "delivery.zip"},
		{"link.json", "real/sales.csv", "delivery.zip"},
		{"receipt.json", "real/sales.csv", "link.zip"},
		{"receipt.json", "real/sales.csv", "link/delivery.zip"},
	} {
		opts.Receipt, opts.Include, opts.ZIP = test.receipt, []string{test.selected}, test.zip
		if _, err := Bundle(t.Context(), opts); err == nil {
			t.Fatal("followed link", test)
		}
	}
	if _, err := os.Stat("other.zip"); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("wrote through dangling link")
	}
	if err := os.Link("receipt.json", "receipt.csv"); err == nil {
		opts := bundleSelection(t, "receipt.csv")
		if _, err := Bundle(t.Context(), opts); err == nil {
			t.Fatal("included the receipt via a hard link")
		}
	}
}

func TestBundleInvalidReceipt(t *testing.T) {
	t.Chdir(t.TempDir())
	bundleFixture(t, "r.csv", []byte("ok"))
	const raw = `{"files":["r.csv"],"row_count":1,"truncated":false,"metadata":{"limit":0,"masked_columns":[],"scope":"query_result","completeness":"complete","output_truncated":false}}`
	opts := BundleOptions{ZIP: "out.zip", Receipt: "receipt.json", Include: []string{"r.csv"}}
	for _, edit := range [][2]string{
		{raw, raw + "{}"}, {raw, raw + strings.Repeat(" ", MaxBundleReceiptBytes)},
		{`"row_count":1,`, `"row_count":1,"manifest":"./R.csv",`},
		{`"row_count":1,`, `"row_count":1,"manifest":null,`},
		{`"row_count":1,`, `"row_count":1,"manifest":"",`},
		{`"row_count":1,`, ""}, {`"row_count":1`, `"row_count":-1`}, {`"truncated":false`, `"truncated":true`},
		{`"truncated":false`, `"truncated":null`}, {`"output_truncated":false`, `"output_truncated":true`},
		{`"masked_columns":[]`, `"masked_columns":[null]`}, {"[]", "[1,1]"}, {"[]", "[2,1]"}, {"[]", "[-1]"},
		{`"metadata":`, `"sql":"private","metadata":`}, {`"scope"`, `"Scope"`}, {"query_result", "supplied_rows"},
		{`"limit":0`, `"limit":1,"limit":0`}, {`"limit":0`, `"limit":0,"input_truncated":false`},
		{`"completeness":"complete"`, `"completeness":"incomplete","completeness":"complete"`},
	} {
		bundleFixture(t, opts.Receipt, []byte(strings.Replace(raw, edit[0], edit[1], 1)))
		if _, err := Bundle(t.Context(), opts); !errors.Is(err, errBundleReceipt) {
			t.Fatalf("expected an invalid receipt for %s, got %v", edit[0], err)
		}
	}
	if _, err := os.Stat(opts.ZIP); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("invalid receipt created an archive")
	}
}

// Cancel on a chunk boundary once the private destination exists. This
// exercises cleanup without racing the filesystem or relying on a timer.
type bundleCancelContext struct {
	context.Context
	cancel context.CancelFunc
	path   string
}

func (c bundleCancelContext) Err() error {
	if info, err := os.Stat(c.path); err == nil && info.Size() > 0 {
		c.cancel()
	}
	return c.Context.Err()
}

func TestBundleCancellation(t *testing.T) {
	t.Chdir(t.TempDir())
	opts := bundleSelection(t, "input.csv")
	var rows bytes.Buffer
	for i := range 50000 {
		fmt.Fprintln(&rows, i)
	}
	bundleFixture(t, "input.csv", rows.Bytes())
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	result, err := Bundle(bundleCancelContext{ctx, cancel, opts.ZIP}, opts)
	if !errors.Is(err, context.Canceled) || result.Version != 0 {
		t.Fatal("expected cancellation and no inventory", err)
	}
	if _, err := os.Stat(opts.ZIP); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("cancelled ZIP left behind")
	}
	input, info, err := openBundleInput("input.csv")
	if err != nil {
		t.Fatal(err)
	}
	defer input.Close()
	// The first compressed write must be cancellable before EOF, even
	// within a single large file.
	ctx, cancel = context.WithCancel(t.Context())
	defer cancel()
	err = result.write(ctx, &cancelAfterWrite{cancel: cancel}, []bundleInput{{input, info, "csv"}}, "")
	offset, seekErr := input.Seek(0, io.SeekCurrent)
	if !errors.Is(err, context.Canceled) || seekErr != nil || offset <= 0 || offset >= info.Size() {
		t.Fatal("did not stop during streaming", offset, err, seekErr)
	}
}
