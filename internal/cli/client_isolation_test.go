package cli

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lealencar/lazydb/internal/clients"
	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/export"
	"github.com/zalando/go-keyring"
)

func TestClientIsolationAliasReports(t *testing.T) {
	isolatedKeyringCLI(t)
	// Even the fallback can execute the template successfully.
	const setup = "CREATE TABLE orders(email TEXT, tag TEXT); INSERT INTO orders VALUES "
	north := schemaFile(t, "north", setup+"('private_north', 'tag_north')")
	south := schemaFile(t, "south", setup+"('mail_south', 'private_south')")
	other := schemaFile(t, "other", setup+"('private_default', 'private_default')")
	t.Setenv("LAZYDB_DSN", config.SQLiteDSN(other))
	saveReportSQL(t, "orders", "SELECT email, tag FROM orders")

	var cfg config.Config
	if err := cfg.AddKeyring("north-live", false, config.SQLiteDSN(north)); err != nil {
		t.Fatal(err)
	}
	cfg.AddConnection(config.Connection{Name: "south-live", Driver: "sqlite", Database: south})
	cfg.AddConnection(config.Connection{Name: "other", Driver: "sqlite", Database: other})
	tenants := []struct {
		name, mask string
		want       []string
	}{
		{"north", "email", []string{"[REDACTED]", "tag_north"}},
		{"south", "tag", []string{"mail_south", "[REDACTED]"}},
	}
	for i, tc := range tenants {
		profile := &cfg.Connections[i]
		if err := json.Unmarshal([]byte(`{"required_report_masks":{"orders":["`+tc.mask+`"]}}`), profile); err != nil {
			t.Fatal(err)
		}
		cfg.Clients = append(cfg.Clients, config.Client{
			Name: tc.name, Profiles: []string{profile.Name}, Aliases: config.ClientAliases{"live": profile.Name},
			Reports: []config.ClientResource{{Name: "orders", Label: "Sales"}},
		})
	}
	if err := config.Save(&cfg); err != nil {
		t.Fatal(err)
	}
	before := readProfileConfig(t)
	_, bare := run(t, "", 2, "--conn", "live", "report", "preview", "orders", "--json")
	checkErrorCode(t, bare, "invalid_profile", "check_profile")

	for _, tc := range tenants {
		selector := tc.name + "/live"
		out, _ := run(t, "", 0, "clients", tc.name, "--json")
		var directory struct{ Clients []clients.Workspace }
		if err := json.Unmarshal([]byte(out), &directory); err != nil || len(directory.Clients) != 1 {
			t.Fatal(out, err)
		}
		group := directory.Clients[0]
		if group.Name != tc.name || len(group.Profiles) != 1 || group.Profiles[0].Name != tc.name+"-live" ||
			!slices.Equal(group.Profiles[0].Aliases, []string{selector}) || len(group.Reports) != 1 || group.Reports[0].Name != "orders" {
			t.Fatalf("unexpected client directory: %s", out)
		}
		out, _ = run(t, "", 0, "--conn", selector, "report", "preview", "orders", "--json")
		var preview struct {
			Columns   []string
			Rows      [][]string
			Truncated bool
		}
		if err := json.Unmarshal([]byte(out), &preview); err != nil || preview.Truncated ||
			!slices.Equal(preview.Columns, []string{"email", "tag"}) || len(preview.Rows) != 1 ||
			!slices.Equal(preview.Rows[0], tc.want) || strings.Contains(out, "private_") {
			t.Fatalf("%s preview: %s", selector, out)
		}
		path := filepath.Join(t.TempDir(), "orders.csv")
		out, _ = run(t, "", 0, "--conn", selector, "report", "run", "orders", "--csv", path, "--json")
		var receipt export.Summary
		if err := json.Unmarshal([]byte(out), &receipt); err != nil || receipt.RowCount != 1 || receipt.Truncated ||
			!slices.Equal(receipt.Files, []string{path}) || receipt.Metadata == nil ||
			!slices.Equal(receipt.Metadata.MaskedColumns, []int{slices.Index(preview.Columns, tc.mask)}) || strings.Contains(out, "private_") {
			t.Fatalf("%s receipt: %s", selector, out)
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		rows, err := csv.NewReader(bytes.NewReader(raw)).ReadAll()
		if err != nil || len(rows) != 2 || !slices.Equal(rows[0], preview.Columns) || !slices.Equal(rows[1], tc.want) {
			t.Fatalf("%s CSV: %q, %v", selector, rows, err)
		}
	}

	// A missing North secret must not reuse South, the active profile or LAZYDB_DSN.
	keyring.MockInit()
	dir := t.TempDir()
	_, diagnostic := run(t, "", 1, "--conn", "north/live", "report", "run", "orders", "--csv", filepath.Join(dir, "orders.csv"), "--json")
	checkErrorCode(t, diagnostic, "invalid_profile", "check_profile")
	if files, err := os.ReadDir(dir); err != nil || len(files) != 0 || strings.Contains(diagnostic, "private_") || readProfileConfig(t) != before {
		t.Fatalf("failed selection changed profiles or produced output: %v %v %s", files, err, diagnostic)
	}
}
