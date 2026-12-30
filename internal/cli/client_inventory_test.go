package cli

import (
	"bytes"
	"database/sql"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/lealencar/lazydb/internal/clients"
	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/export"
	"github.com/lealencar/lazydb/internal/receipts"
	"github.com/lealencar/lazydb/internal/testutil"
)

// Keep the ordinary suite small. Both sizes use the same fixtures and checks,
// including a valid but unrelated ambient and remembered target.
func TestClientIsolationInventory(t *testing.T) {
	size := 6
	switch os.Getenv("LAZYDB_TEST_CLIENTS") {
	case "":
	case "100":
		size = 100
	default:
		t.Fatal("leave LAZYDB_TEST_CLIENTS unset or set it to 100")
	}
	all := newClientInventory(t, size)
	checkInventoryDirectory(t, all)
	for _, c := range all {
		c.checkAlias(t)
	}
	t.Logf("checked %d alias selections, catalogs and masked previews", size)

	first, middle, guarded := all[0], all[size/2], all[size-1]
	checkInventoryBatch(t, []inventoryClient{first, middle, all[1], guarded})
	checkInventoryReceipts(t, []inventoryClient{first, middle}, all[2])
	checkInventoryWorkspaces(t, first, middle, guarded)
}

type inventoryClient struct {
	name, profile, path, source, snippet, detail string
	guarded                                      bool
	masked                                       []int
	row                                          []string
}

func (c inventoryClient) alias() string { return c.name + "/live" }

var inventoryColumns = []string{"owner", "m0", "m1", "m2", "m3", "m4", "m5", "m6"}

func newClientInventory(t *testing.T, size int) []inventoryClient {
	t.Helper()
	root := testutil.RealTempDir(t)
	for _, key := range []string{"HOME", "USERPROFILE", "APPDATA", "XDG_CONFIG_HOME"} {
		t.Setenv(key, root)
	}
	t.Setenv("LAZYDB_AUDIT_DIR", "")
	t.Setenv("LAZYDB_ACTIVITY", "")
	t.Setenv("NO_COLOR", "1")
	cfg := &config.Config{History: true, Snippets: map[string]string{}, Connections: make([]config.Connection, size)}
	cfg.Appearance = config.Appearance{Theme: "terminal", Icons: new(false), ReducedMotion: true, RelatedPreview: new(false)}
	all := make([]inventoryClient, size)
	for i := range all {
		id := fmt.Sprintf("%03d", i+1)
		c := inventoryClient{name: "c" + id, profile: "reader-" + id, source: "site_" + id, detail: "detail-" + id, guarded: i == size-1,
			path: filepath.Join(root, id, "client.db"), snippet: "SELECT owner FROM orders /*draft" + id + "*/"}
		if os.Mkdir(filepath.Dir(c.path), 0700) != nil {
			t.Fatal("cannot prepare private inventory directory")
		}
		// Seven bit positions give each of the 100 profiles a different
		// nonempty mask on the same report, with one always-visible owner.
		var labels []string
		values := []any{"行" + id}
		c.row = []string{"行" + id}
		for j, label := range inventoryColumns[1:] {
			cell := "cell_" + id + "_" + label
			values = append(values, cell)
			if (i+1)&(1<<j) != 0 {
				labels = append(labels, label)
				c.masked = append(c.masked, j+1)
				cell = "[REDACTED]"
			}
			c.row = append(c.row, cell)
		}
		conn, err := sql.Open("sqlite", c.path)
		if err != nil {
			t.Fatal("cannot open inventory fixture")
		}
		_, err = conn.ExecContext(t.Context(), "CREATE TABLE orders("+strings.Join(inventoryColumns, " TEXT, ")+" TEXT, "+c.source+" TEXT)")
		if err == nil {
			_, err = conn.ExecContext(t.Context(), "INSERT INTO orders VALUES(?,?,?,?,?,?,?,?,NULL)", values...)
		}
		if closeErr := conn.Close(); err != nil || closeErr != nil {
			t.Fatalf("cannot seed client %d", i+1)
		}
		p := config.Connection{Name: c.profile, Driver: "sqlite", Database: c.path, Production: c.guarded}
		raw, err := json.Marshal(map[string]any{"required_report_masks": map[string][]string{"orders": labels}})
		if err != nil || json.Unmarshal(raw, &p) != nil {
			t.Fatal("cannot declare inventory masks")
		}
		// Deliberately disagree with directory order.
		cfg.Connections[size-1-i] = p
		query := "lookup-" + id
		cfg.Snippets[query] = c.snippet
		saveReportSQL(t, c.detail, "SELECT owner FROM orders WHERE owner = {{"+c.source+":text}}")
		cfg.Clients = append(cfg.Clients, config.Client{
			Name: c.name, Profiles: []string{c.profile}, Aliases: config.ClientAliases{"live": c.profile},
			Queries: []config.ClientResource{{Name: query, Label: "Local order"}},
			Reports: []config.ClientResource{{Name: "orders", Label: "Sales"}, {Name: c.detail, Label: "Detail"}},
		})
		all[i] = c
	}
	cfg.ActiveConnIndex = 1
	t.Setenv("LAZYDB_DSN", config.SQLiteDSN(all[2].path))
	if config.Save(cfg) != nil {
		t.Fatal("cannot save temporary inventory")
	}
	saveReportSQL(t, "orders", "SELECT "+strings.Join(inventoryColumns, ", ")+" FROM orders")
	return all
}

// Never put arguments, driver diagnostics, paths, frames or rows into a
// failure report, including on unexpected CLI exit codes.
func inventoryCLI(t *testing.T, code int, dst any, args ...string) {
	t.Helper()
	var out, stderr bytes.Buffer
	got := Run(t.Context(), "test", append(slices.Clone(args), "--json"), nil, &out, &stderr)
	if got != code || code == 0 && stderr.Len() != 0 || code != 0 && !json.Valid(stderr.Bytes()) || inventoryData(stderr.Bytes()) {
		t.Fatalf("unexpected CLI outcome or unsafe diagnostic (status %d, expected %d)", got, code)
	}
	if dst == nil {
		if out.Len() != 0 {
			t.Fatal("rejected selection produced output")
		}
		return
	}
	if json.Unmarshal(out.Bytes(), dst) != nil {
		t.Fatal("invalid inventory response")
	}
	if _, preview := dst.(*db.QueryResult); !preview && inventoryData(out.Bytes()) {
		t.Fatal("data in inventory metadata")
	}
}

func inventoryData(raw []byte) bool {
	return bytes.Contains(raw, []byte("行")) || bytes.Contains(raw, []byte("cell_")) || bytes.Contains(raw, []byte("SELECT owner"))
}

func checkInventoryDirectory(t *testing.T, all []inventoryClient) {
	var got struct{ Clients []clients.Workspace }
	inventoryCLI(t, 0, &got, "clients")
	if len(got.Clients) != len(all) {
		t.Fatal("incomplete inventory")
	}
	for i, c := range all {
		w := got.Clients[i]
		if w.Name != c.name || len(w.Profiles) != 1 || w.Profiles[0].Name != c.profile || w.Profiles[0].Status != "ok" ||
			w.Profiles[0].Production != c.guarded || !slices.Equal(w.Profiles[0].Aliases, []string{c.alias()}) ||
			len(w.Queries) != 1 || w.Queries[0].Status != "ok" || w.Queries[0].Name != fmt.Sprintf("lookup-%03d", i+1) || w.Queries[0].Label != "Local order" ||
			len(w.Reports) != 2 || w.Reports[0].Status != "ok" || w.Reports[0].Name != "orders" || w.Reports[0].Label != "Sales" ||
			w.Reports[1].Status != "ok" || w.Reports[1].Name != c.detail || w.Reports[1].Label != "Detail" {
			t.Fatalf("wrong workspace metadata at position %d", i)
		}
	}
	inventoryCLI(t, 2, nil, "--conn", "live", "report", "preview", "orders")
}

func (c inventoryClient) checkAlias(t *testing.T) {
	var catalog struct{ Columns []db.ColumnInfo }
	inventoryCLI(t, 0, &catalog, "--conn", c.alias(), "describe", "main", "orders")
	want := append(slices.Clone(inventoryColumns), c.source)
	if len(catalog.Columns) != len(want) {
		t.Fatal("incomplete client catalog")
	}
	for i, col := range catalog.Columns {
		if col.Name != want[i] {
			t.Fatal("alias selected the wrong catalog")
		}
	}
	var preview db.QueryResult
	inventoryCLI(t, 0, &preview, "--conn", c.alias(), "report", "preview", "orders", "--limit", "1")
	if preview.Truncated || !slices.Equal(preview.Columns, inventoryColumns) || len(preview.Rows) != 1 || !slices.Equal(preview.Rows[0], c.row) {
		t.Fatal("alias preview has wrong owner or masks")
	}
}

func (c inventoryClient) checkCSV(t *testing.T, receipt *export.Summary, dir string) {
	t.Helper()
	if receipt == nil || receipt.RowCount != 1 || receipt.Truncated || receipt.Metadata == nil || receipt.Metadata.Completeness != "complete" ||
		!slices.Equal(receipt.Metadata.MaskedColumns, c.masked) || len(receipt.Files) != 1 || filepath.Dir(receipt.Files[0]) != dir || filepath.Ext(receipt.Files[0]) != ".csv" {
		t.Fatal("receipt has wrong destination, completeness or masks")
	}
	if files, err := os.ReadDir(dir); err != nil || len(files) != 1 {
		t.Fatal("unexpected files in target directory")
	}
	raw, err := os.ReadFile(receipt.Files[0])
	rows, parseErr := csv.NewReader(bytes.NewReader(raw)).ReadAll()
	if err != nil || parseErr != nil || len(rows) != 2 || !slices.Equal(rows[0], inventoryColumns) || !slices.Equal(rows[1], c.row) {
		t.Fatal("export contains wrong client, column or mask")
	}
}

func checkInventoryBatch(t *testing.T, selected []inventoryClient) {
	dir := testutil.RealTempDir(t)
	base := []string{"batch", "report", "orders", "--output-dir", dir, "--output-format", "csv", "--concurrency", "1", "--timeout", "5s", "--require-complete"}
	guarded := selected[3]
	inventoryCLI(t, 2, nil, append(base, "--clients", guarded.name, "--allow-production")...)
	inventoryCLI(t, 2, nil, append(base, "--target", guarded.alias())...)
	inventoryCLI(t, 2, nil, append(base, "--clients", selected[0].name, "--target", selected[0].alias())...)
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Fatal("rejected batch wrote files")
	}

	args := append(base, "--clients", selected[0].name+","+selected[1].name, "--target", selected[2].alias(), "--target", guarded.alias())
	approved := append(slices.Clone(args), "--allow-production")
	// The missing database must fail without using either fallback. Restore
	// that exact file before retrying only the failed target.
	path := selected[1].path
	if os.Rename(path, path+".held") != nil {
		t.Fatal("cannot isolate failing client")
	}
	var first, retry batchResult
	inventoryCLI(t, 1, &first, approved...)
	if os.Rename(path+".held", path) != nil {
		t.Fatal("cannot restore failing client")
	}
	verify := func(r batchResult, statuses []string) {
		t.Helper()
		root := filepath.Dir(r.Manifest)
		if filepath.Dir(root) != dir || len(r.Targets) != len(selected) || r.Report != "orders" || !r.RequireComplete || r.Concurrency != 1 {
			t.Fatal("wrong batch scope")
		}
		m, err := readBatchManifest(r.Manifest)
		if err != nil || !reflect.DeepEqual(m.batchResult, r) {
			t.Fatal("manifest does not match the batch")
		}
		for i, c := range selected {
			item := r.Targets[i]
			if item.Profile != c.profile || item.Client != c.name || item.Production != c.guarded || item.MaskCount != len(c.masked) || item.Status != statuses[i] {
				t.Fatalf("wrong batch identity or outcome at position %d", i)
			}
			target := filepath.Join(root, fmt.Sprintf("target-%03d", i+1))
			if item.Status == "succeeded" {
				c.checkCSV(t, item.Receipt, target)
			} else if _, err := os.Stat(target); !os.IsNotExist(err) || item.Receipt != nil {
				t.Fatal("failed or skipped client received files")
			}
		}
		if entries, err := os.ReadDir(root); err != nil || len(entries) != r.Succeeded+1 {
			t.Fatal("unexpected batch outputs")
		}
	}
	statuses := []string{"succeeded", "failed", "succeeded", "succeeded"}
	verify(first, statuses)
	if first.Failed != 1 || first.Succeeded != 3 || first.Targets[1].Stage != "connect" {
		t.Fatal("failed target was not isolated")
	}
	inventoryCLI(t, 2, nil, append(args, "--retry-failed", first.Manifest)...)
	inventoryCLI(t, 0, &retry, append(approved, "--retry-failed", first.Manifest)...)
	if retry.Succeeded != 1 || retry.Failed != 0 || retry.Manifest == first.Manifest {
		t.Fatal("wrong retry scope")
	}
	verify(retry, []string{"skipped", "succeeded", "skipped", "skipped"})
	verify(first, statuses)
	t.Log("guarded batch passed with three successes, one isolated failure and one successful retry")
}

func checkInventoryReceipts(t *testing.T, selected []inventoryClient, other inventoryClient) {
	saved := make(map[string]string)
	for _, c := range selected {
		dir := testutil.RealTempDir(t)
		var receipt export.Summary
		inventoryCLI(t, 0, &receipt, "--conn", c.alias(), "report", "run", "orders", "--csv", filepath.Join(dir, "orders.csv"), "--keep-receipts", "2")
		c.checkCSV(t, &receipt, dir)
		saved[c.profile] = receipt.Files[0]
	}
	for _, c := range append(slices.Clone(selected), other) {
		var page receipts.Page
		inventoryCLI(t, 0, &page, "receipts", "list", c.profile)
		if c.name == other.name {
			if len(page.Receipts) != 0 {
				t.Fatal("unexpected receipt for unselected profile")
			}
			continue
		}
		if page.Truncated || len(page.Receipts) != 1 {
			t.Fatal("wrong receipt history scope")
		}
		entry := page.Receipts[0]
		if entry.Profile != c.profile || entry.Report != "orders" || entry.Target != "saved" || !slices.Equal(entry.Metadata.MaskedColumns, c.masked) {
			t.Fatal("receipt history lost the resolved profile or masks")
		}
		var paths receipts.Paths
		inventoryCLI(t, 0, &paths, "receipts", "paths", strconv.FormatInt(entry.ID, 10))
		if len(paths.Files) != 1 || paths.Files[0].Status != "available" {
			t.Fatal("receipt history lost its file")
		}
		if paths.Files[0].Path != saved[c.profile] {
			t.Fatal("history points at another client's file")
		}
	}
}
