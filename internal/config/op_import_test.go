package config

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestOPImportSelectionValidation(t *testing.T) {
	const first = `{"name":"first","item":"i1","url_field":"url"}`
	const prefix = `{"version":1,"vault":"v1","profiles":[` + first + `,`
	const valid = prefix + `{"name":"db","item":"i2","fields":{"driver":"oracle","service_field":"PDB","port_field":"Network/Port"}}]}`
	cfg := Config{ActiveConnIndex: -1}
	next, review, err := cfg.PlanOPImport([]byte(valid))
	if err != nil || next == nil || next.ActiveConnIndex != -1 || len(next.Connections) != 2 || len(review.Profiles) != 2 ||
		next.Connections[1].OPFields.ServiceField != "PDB" || next.Connections[1].OPFields.DatabaseField != "" ||
		next.Connections[1].OPFields.PortField != "Network/Port" || review.Profiles[1].Driver != "oracle" {
		t.Fatal("missing valid Oracle mapping")
	}
	bad := []string{
		valid + valid, strings.Repeat(" ", MaxImportBytes) + valid, strings.Replace(valid, "v1", "", 1),
		strings.Replace(valid, "v1", "--private", 1), strings.Replace(valid, "v1", "other/private", 1),
		strings.Replace(valid, "vault", "Vault", 1), strings.Replace(valid, `"v1"`, `"v1","vault":"private"`, 1),
		`{"version":1,"vault":"v1","profiles":[]}`, `{"version":1,"profiles":[` + first + `]}`,
		`{"version":1,"vault":"v1","profiles":[` + strings.Repeat(first+",", MaxImportProfiles) + first + `]}`,
	}
	for _, row := range []string{
		`{"name":"db","item":"i2"}`, `{"name":"db","url_field":"url"}`, `{"name":"db","env":"PRIVATE_URL"}`,
		`{"name":"db","item":"other/private","url_field":"url"}`,
		`{"name":"db","item":"i2","url_field":""}`,
		`{"name":"db","item":"i2","url_field":"private/url"}`,
		`{"name":"db","item":"i2","url_field":"postgres://private@host/db"}`,
		`{"name":"db","item":"i2","url_field":"url","fields":{"driver":"postgres"}}`,
		`{"name":"db","item":"i2","url_field":"url","password":"private"}`,
		`{"name":"db","item":"i2","url_field":"url","production":null}`,
		`{"name":"db","item":"i2","url_field":"url","production":false,"production":true}`,
		`{"name":"db","item":"i2","url_field":"url","client":""}`,
		`{"name":"private\u001b","item":"i2","url_field":"url"}`,
		`{"name":"db","item":"i2","fields":{"driver":"postgres","item":"op://private/other"}}`,
		`{"name":"db","item":"i2","fields":{"driver":"postgres","password_field":"op://private/db/field"}}`,
		`{"name":"db","item":"i2","fields":{"driver":"postgres","password_field":"username"}}`,
		`{"name":"db","item":"i2","fields":{"driver":"postgres","host_field":""}}`,
		`{"name":"db","item":"i2","fields":{"driver":"sqlite"}}`,
		`{"name":"db","item":"i2","fields":{"driver":"oracle","database_field":"private"}}`,
	} {
		bad = append(bad, prefix+row+`]}`)
	}
	for i, raw := range bad {
		next, review, err := cfg.PlanOPImport([]byte(raw))
		if err == nil || next != nil || review.Profiles != nil || review.ReviewID != "" || strings.Contains(err.Error(), "private") || len(cfg.Connections) != 0 {
			t.Errorf("invalid selection %d accepted, leaked input or returned partial plan", i)
		}
	}
}

func TestOPOnboardingStageAndRollback(t *testing.T) {
	home := t.TempDir()
	for _, key := range []string{"XDG_CONFIG_HOME", "APPDATA", "HOME", "USERPROFILE"} {
		t.Setenv(key, home)
	}
	cfg := &Config{
		Connections: []Connection{{Name: "old", Env: "OLD_URL"}, {Name: "North/reserved", Env: "OTHER_URL"}},
		Clients:     []Client{{Name: "North", Profiles: []string{"old"}, Aliases: ClientAliases{"dev": "old"}}},
	}
	if err := Save(cfg); err != nil {
		t.Fatal(err)
	}
	const raw = `{"version":2,"vault":"vault","client":{"name":"North","create":false},"profiles":[
		{"name":"db1","alias":"qa","item":"i1","url_field":"field"},
		{"name":"db2","alias":"live","item":"i2","url_field":"field","required_report_masks":{"Orders-1":["email"]}}]}`
	for _, invalid := range [][2]string{
		{`"version":2`, `"version":1`}, {`"create":false`, `"create":true`}, {`,"create":false`, ""}, {"North", "Missing"},
		{`"alias":"live"`, `"alias":"reserved"`}, {`"alias":"live"`, `"client":"North"`}, {`"alias":"live"`, `"alias":"live","client":"North"`},
		{"live", "private/alias"}, {"Orders-1", "bad.private"}, {`["email"]`, `[]`}, {`["email"]`, `["private,label"]`},
		{`["email"]`, `["email"],"orders-1":["private"]`}, {`["email"]`, `["email"],"Orders-1":["private"]`},
	} {
		next, review, err := cfg.PlanOPImport([]byte(strings.Replace(raw, invalid[0], invalid[1], 1)))
		if next != nil || review.ReviewID != "" || err == nil && review.Conflicts == 0 || err != nil && strings.Contains(err.Error(), "private") {
			t.Errorf("invalid plan accepted or leaked input for %q", invalid[0])
		}
	}
	next, review, err := cfg.PlanOPImport([]byte(raw))
	if err != nil || review.ReviewID == "" || next.Clients[0].Aliases["qa"] != "db1" ||
		len(cfg.Clients[0].Aliases) != 1 || len(cfg.Clients[0].Profiles) != 1 || len(cfg.Connections) != 2 {
		t.Fatal("plan mutated original client or failed", err)
	}
	path, _ := Path()
	assertUnchanged := func(ctx context.Context) {
		t.Helper()
		before, err := os.ReadFile(path)
		if err != nil || cfg.SaveOPImport(ctx, next) == nil {
			t.Fatal("expected failed save")
		}
		after, err := os.ReadFile(path)
		files, listErr := os.ReadDir(filepath.Dir(path))
		if err != nil || listErr != nil || len(files) != 1 || !bytes.Equal(before, after) {
			t.Fatal("failed save left staged file or changed config")
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	assertUnchanged(ctx)
	changed := *cfg
	changed.History = true
	if err := Save(&changed); err != nil {
		t.Fatal(err)
	}
	assertUnchanged(t.Context())
}
