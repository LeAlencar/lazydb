package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestPlanImportRejectsInvalidManifests(t *testing.T) {
	t.Chdir(t.TempDir())
	const entry = `{"name":"test","env":"TEST_URL"}`
	const valid = `{"version":1,"profiles":[` + entry + `]}`
	cfg := Config{ActiveConnIndex: -1}
	bad := []string{
		"", "null", "{}", "[]", valid + valid, valid + "private",
		`{"version":1,"profiles":[]}`, `{"version":1,"profiles":null}`,
		`{"version":1,"profiles":[null]}`, `{"profiles":[` + entry + `]}`,
		`{"version":2,"profiles":[` + entry + `]}`,
		`{"version":1.0,"profiles":[` + entry + `]}`,
		`{"version":"1","profiles":[` + entry + `]}`,
		`{"version":1,"version":1,"profiles":[` + entry + `]}`,
		`{"version":1,"Profiles":[` + entry + `]}`,
		`{"version":1,"profiles":[],"profiles":[` + entry + `]}`,
		`{"version":1,"private":true,"profiles":[` + entry + `]}`,
		strings.Replace(valid, "test", "\xff", 1),
		strings.Repeat(" ", MaxImportBytes) + valid,
	}
	for _, invalid := range []string{
		entry, `{}`, `{"name":"other"}`, `{"env":"OTHER_URL"}`,
		`{"Name":"other","env":"OTHER_URL"}`, `{"name":"other","e\u006ev":"private","env":"OTHER_URL"}`,
		`{"name":"other","env":"OTHER_URL","production":false,"production":true}`,
		`{"name":"other","env":"OTHER_URL","production":"false"}`,
		`{"name":"other","env":"OTHER_URL","production":null}`,
		`{"name":"other","env":"OTHER_URL","client":null}`,
		`{"name":"other","env":"OTHER_URL","client":""}`,
		`{"name":"other","env":"OTHER_URL","client":"unknown"}`,
		`{"name":"other","env":"","sqlite":"file"}`,
		`{"name":"other","env":"OTHER_URL","sqlite":""}`,
		`{"name":"other","env":"OTHER_URL","sqlite":null}`,
		`{"name":"other","env":"OTHER_URL","sqlite":"private"}`,
		`{"name":"other","secret_ref":""}`,
		`{"name":"other","secret_ref":null}`,
		`{"name":"other","secret_ref":42}`,
		`{"name":"other","secret_ref":"postgres://private@host/db"}`,
		`{"name":"other","secret_ref":"unknown://private/item/field"}`,
		`{"name":"other","secret_ref":"op://private/item"}`,
		`{"name":"other","secret_ref":"op://private/item/url","env":""}`,
		`{"name":"other","secret_ref":"op://private/item/url","sqlite":"file"}`,
		`{"name":"other","secret_ref":"op://private/item/url","secret_ref":"op://private/item/url"}`,
		`{"name":"other","env":"postgres://private@host/db"}`,
		`{"name":"other","env":"$(private)"}`, `{"name":"other","env":""}`,
		`{"name":"other","sqlite":"sqlite:/private.db"}`, `{"name":"other","sqlite":"file:private"}`,
		`{"name":"other","sqlite":"//private/path"}`, `{"name":"other","sqlite":"."}`,
		`{"name":"other","sqlite":"private\u0000"}`, `{"name":"other","sqlite":"missing-private.db"}`,
		`{"name":"other","sqlite":""}`, `{"name":"other","env":"1private"}`,
		`{"name":"postgres://private@host/db","env":"X"}`, `{"name":"password=private","env":"X"}`,
		`{"name":"private\u001b","env":"X"}`, `{"name":"private\u202e","env":"X"}`,
		`{"name":"dsn-0123456789abcdef0123456789abcdef","env":"X"}`,
		`{"name":" private","env":"X"}`, `{"name":"private ","env":"X"}`,
		`{"name":"\ud800","env":"X"}`, `{"name":"` + strings.Repeat("a", 129) + `","env":"X"}`,
	} {
		bad = append(bad, `{"version":1,"profiles":[`+entry+`,`+invalid+`]}`)
	}
	for _, key := range []string{"password", "dsn", "keyring", "secret_ref", "command", "host", "url", "driver", "ssh", "private", "required_report_masks"} {
		bad = append(bad, `{"version":1,"profiles":[{"name":"other","env":"X","`+key+`":"private"}]}`)
	}
	for i, raw := range bad {
		next, public, err := cfg.PlanImport([]byte(raw))
		if err == nil || next != nil || public != nil || strings.Contains(err.Error(), "private") {
			t.Errorf("case %d accepted invalid input, returned a partial plan or leaked input: %v", i, err)
		}
	}
}

func TestPlanImportBounds(t *testing.T) {
	cfg := Config{ActiveConnIndex: -1}
	entries := make([]string, MaxImportProfiles+1)
	for i := range entries {
		entries[i] = fmt.Sprintf(`{"name":"db%d","env":"DB%d_URL"}`, i, i)
	}
	manifest := func(n int) string {
		return `{"version":1,"profiles":[` + strings.Join(entries[:n], ",") + `]}`
	}
	atLimit := manifest(MaxImportProfiles)
	atLimit += strings.Repeat(" ", MaxImportBytes-len(atLimit))
	if _, public, err := cfg.PlanImport([]byte(atLimit)); err != nil || len(public) != MaxImportProfiles {
		t.Fatal("valid batch at limits rejected", err)
	}
	if _, _, err := cfg.PlanImport([]byte(manifest(len(entries)))); err == nil {
		t.Fatal("accepted too many profiles")
	}
}

func TestPlanImportIsolatedCandidate(t *testing.T) {
	cfg := Config{
		Connections: []Connection{{Name: "current", Env: "OLD_URL"}, {Name: "spare"}},
		Clients:     []Client{{Name: "North", Profiles: []string{"current", "spare"}}},
	}
	// Appending to subslices must not change the original backing storage.
	connections, names := cfg.Connections, cfg.Clients[0].Profiles
	cfg.Connections, cfg.Clients[0].Profiles = connections[:1], names[:1]
	const good = `{"version":1,"profiles":[{"name":"Current","env":"OTHER_URL","client":"North"}`
	for _, suffix := range []string{`]}`, `,{"name":"current","env":"X"}]}`, `,{"name":"new","env":"X","client":"north"}]}`} {
		next, _, err := cfg.PlanImport([]byte(good + suffix))
		if suffix == `]}` {
			if err != nil || next.ClientForProfile("Current") != "North" {
				t.Fatal("expected a separate, case-sensitive plan", err)
			}
		} else if err == nil || next != nil {
			t.Fatal("missed a late conflict")
		}
		if len(cfg.Connections) != 1 || len(cfg.Clients[0].Profiles) != 1 || connections[1].Name != "spare" || names[1] != "spare" {
			t.Fatal("planning changed the original configuration")
		}
	}
}

func TestImportConfigKeys(t *testing.T) {
	// Test the duplicate-key pass independently of the installed config schema.
	for _, tc := range []struct {
		raw string
		ok  bool
	}{
		{`{"clients":[{"aliases":{"prod":"a","Prod":"b","produção":"c"}}]}`, true},
		{`{"clients":[{"aliases":{"prod":"a","prod":"b"}}]}`, false},
		{`{"clients":[{"aliases":{"prod":"a"},"Aliases":{"prod":"b"}}]}`, false},
		{`{"clients":[{"name":"a","Name":"b"}]}`, false},
		{`{"profiles":[{"env":"A","Env":"B"}]}`, false},
	} {
		var cfg map[string]any
		if decodeImportJSON([]byte(tc.raw), &cfg, false) != tc.ok {
			t.Errorf("unexpected config key validation for %s", tc.raw)
		}
	}
}

func TestLoadForImportPreservesConfig(t *testing.T) {
	home := t.TempDir()
	for _, env := range []string{"XDG_CONFIG_HOME", "APPDATA", "HOME", "USERPROFILE"} {
		t.Setenv(env, home)
	}
	path, err := Path()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	const raw = `{
		"connections":[{"name":"legacy","username":"reader","password":"private","port":5432,"host":"db.invalid","database":"shop",
			"required_report_masks":{"sales":["email"]}},
			{"name":"locked","keyring":"dsn-1234567890abcdef1234567890abcdef","ssh":{"user":"readonly","host":"jump.invalid"}}],
		"active_conn_index":1,
		"clients":[{"name":"North","profiles":["legacy"],"queries":[{"name":"qry","label":"Sample"}],"reports":[{"name":"sales"}]}],
		"appearance":{"icons":false},"history":true,"session":{"enabled":true,"drafts":true},
		"snippets":{"qry":"SELECT 1","Qry":"SELECT 2","São":"SELECT 3"},"keybindings":{"pin":"P"}
	}`
	if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	var want Config
	if err := json.Unmarshal([]byte(raw), &want); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadForImport()
	if err != nil {
		t.Fatal(err)
	}
	next, _, err := cfg.PlanImport([]byte(`{"version":1,"profiles":[{"name":"new","env":"URL","client":"North"}]}`))
	if err != nil || !reflect.DeepEqual(cfg, &want) {
		t.Fatal("original configuration changed", err)
	}
	want.Connections = append(want.Connections, Connection{Name: "new", Env: "URL"})
	want.Clients[0].Profiles = append(want.Clients[0].Profiles, "new")
	if err := Save(next); err != nil {
		t.Fatal(err)
	}
	if got, err := Load(); err != nil || !reflect.DeepEqual(got, &want) {
		t.Fatal("import lost an existing setting", err)
	}
}
