package config

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestSecretRefProfile(t *testing.T) {
	isolateKeyring(t)
	t.Setenv("PATH", t.TempDir())
	t.Setenv("WORK_URL", dummyDSN)
	const raw = `{"name":"work","secret_ref":"op://work/item/url","production":true,"ssh":{"user":"jump","host":"gateway"},"required_report_masks":{"orders":["email"]}}`
	var c Connection
	if err := json.Unmarshal([]byte(raw), &c); err != nil || c.Validate() != nil || c.DSN() != "" || c.SSH == nil || !c.Production || len(c.RequiredReportMasks("orders")) != 1 {
		t.Fatal("invalid reference or lost settings")
	}
	cfg := &Config{Connections: []Connection{c}}
	if err := Save(cfg); err != nil || !errors.Is(cfg.MigrateKeyring(0), ErrNotMigratable) {
		t.Fatal("offline save or migration guard failed")
	}
	if err := cfg.DeleteProfile(0); err != nil {
		t.Fatal(err)
	}
	for _, conflict := range []string{`"driver":"postgres"`, `"env":"WORK_URL"`, `"keyring":"dsn-00000000000000000000000000000000"`,
		`"host":"host"`, `"port":5432`, `"database":"db"`, `"username":"user"`, `"password":"never_print"`, `"ssl_mode":"disable"`} {
		var mixed Connection
		if err := json.Unmarshal([]byte(raw[:len(raw)-1]+","+conflict+"}"), &mixed); err != nil {
			t.Fatal(err)
		}
		if mixed.Validate() == nil || mixed.DSN() != "" || Save(&Config{Connections: []Connection{mixed}}) == nil {
			t.Error("accepted mixed profile")
		}
		if got, err := mixed.ResolveDSNContext(t.Context()); err == nil || got != "" || strings.Contains(err.Error(), "never_print") {
			t.Error("selected a fallback or disclosed credentials")
		}
	}
	for _, value := range []string{`""`, `null`, `{"url":"never_print"}`, `"op://work/a/b","secret_ref":"op://work/a/c"`} {
		var mixed Connection
		err := json.Unmarshal([]byte(`{"name":"work","env":"WORK_URL","secret_ref":`+value+"}"), &mixed)
		if err == nil || strings.Contains(err.Error(), "never_print") {
			t.Fatal("ambiguous secret_ref decoded or leaked")
		}
	}
}
