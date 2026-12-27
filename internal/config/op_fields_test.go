package config

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

const opMapping = `{"item":"op://work/item","driver":"postgres","host_field":"host","database_field":"database","username_field":"username","password_field":"password"}`

func TestOPFieldsProfile(t *testing.T) {
	isolateKeyring(t)
	t.Setenv("PATH", t.TempDir())
	const raw = `{"name":"work","op_fields":` + opMapping + `,"production":true,"ssh":{"user":"jump","host":"gateway"},"required_report_masks":{"orders":["email"]}}`
	var c Connection
	if err := json.Unmarshal([]byte(raw), &c); err != nil || c.Validate() != nil || !c.HasSecretRef() || c.DSN() != "" ||
		c.SSH == nil || !c.Production || len(c.RequiredReportMasks("orders")) != 1 {
		t.Fatal("invalid mapping or lost profile settings")
	}
	cfg := &Config{Connections: []Connection{c}}
	if Save(cfg) != nil || !errors.Is(cfg.MigrateKeyring(0), ErrNotMigratable) {
		t.Fatal("offline save or migration guard failed")
	}
	loaded, err := LoadForImport()
	if err != nil || loaded.ActiveConnection().OPFields != c.OPFields || loaded.DeleteProfile(0) != nil {
		t.Fatal("mapping did not round-trip")
	}
	for _, conflict := range []string{
		`"driver":"postgres"`, `"env":"WORK_URL"`, `"keyring":"dsn-00000000000000000000000000000000"`,
		`"secret_ref":"op://work/item/url"`, `"host":"private"`, `"port":5432`, `"database":"db"`,
		`"username":"user"`, `"password":"private"`, `"ssl_mode":"disable"`,
	} {
		var mixed Connection
		if err := json.Unmarshal([]byte(raw[:len(raw)-1]+","+conflict+"}"), &mixed); err != nil {
			t.Fatal(err)
		}
		if mixed.Validate() == nil || mixed.DSN() != "" || Save(&Config{Connections: []Connection{mixed}}) == nil {
			t.Fatal("accepted mixed profile")
		}
		if got, err := mixed.ResolveDSNContext(t.Context()); err == nil || got != "" || strings.Contains(err.Error(), "private") {
			t.Fatal("selected a fallback or disclosed credentials")
		}
	}
}

func TestOPFieldsStrictDecoding(t *testing.T) {
	for _, value := range []string{
		"null", "{}", "[]", `"private"`, opMapping + `,"op_fields":` + opMapping,
		`{"driver":"sqlite","driver":"mysql"}`, `{"item":null}`, `{"port_field":""}`, `{"port_field":null}`,
		`{"password":"private"}`, `{"Password_Field":"private"}`, `{"template":"private"}`, `{"port_field":123}`,
	} {
		var c Connection
		if err := json.Unmarshal([]byte(`{"name":"a","env":"URL","op_fields":`+value+`}`), &c); err == nil || strings.Contains(err.Error(), "private") {
			t.Fatal("unsafe or ambiguous mapping decoded")
		}
	}
	cfg := Config{ActiveConnIndex: -1}
	for _, extra := range []string{`,"env":""`, `,"secret_ref":"op://a/b/url"`, `,"sqlite":"private"`, `,"password":"private"`} {
		raw := `{"version":1,"profiles":[{"name":"work","op_fields":` + opMapping + extra + `}]}`
		if next, public, err := cfg.PlanImport([]byte(raw)); err == nil || next != nil || public != nil || strings.Contains(err.Error(), "private") {
			t.Fatal("import accepted conflicting profile sources")
		}
	}
}
