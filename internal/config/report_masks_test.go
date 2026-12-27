package config

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

func TestRequiredReportMasksInvalid(t *testing.T) {
	for _, value := range []string{
		`null`, `[]`, `{}`, `{"orders":null}`, `{"orders":[]}`,
		`{"orders":[null]}`, `{"orders":["private"," "]}`, `{"orders":["a,b"]}`,
		`{"orders":["private\u0000"]}`, `{"orders":["\ud800"]}`, "{\"orders\":[\"\xff\"]}",
		`{"../private":["email"]}`, `{"orders.sql":["email"]}`, `{"orders":"private"}`,
		`{"orders":["private"],"orders":["tag"]}`, `{"Orders":["private"],"orders":["tag"]}`,
		`{"orders":["private"]},"REQUIRED_REPORT_MASKS":{"orders":["tag"]}`,
	} {
		var c Connection
		err := json.Unmarshal([]byte(`{"name":"client","required_report_masks":`+value+`}`), &c)
		if err == nil || strings.Contains(err.Error(), "private") || !strings.Contains(err.Error(), "required_report_masks") {
			t.Errorf("unsafe or missing diagnostic for %q: %v", value, err)
		}
	}
}

func TestRequiredReportMasksSurviveKeyringMigration(t *testing.T) {
	isolateKeyring(t)
	var c Connection
	if err := json.Unmarshal([]byte(`{"name":"client","host":"host.invalid","port":5432,"database":"example","username":"dummy",
		"required_report_masks":{"Orders":[" email ", "Número"],"contacts":["phone"]}}`), &c); err != nil {
		t.Fatal(err)
	}
	cfg := &Config{}
	cfg.AddConnection(c)
	labels := c.RequiredReportMasks("orders")
	if !slices.Equal(labels, []string{"email", "Número"}) || c.RequiredReportMasks("other") != nil {
		t.Fatalf("unexpected rules %v", labels)
	}
	labels[0] = "changed"
	if err := cfg.MigrateKeyring(0); err != nil {
		t.Fatal(err)
	}
	got, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	profile := got.ActiveConnection()
	if profile == nil || profile.Keyring == "" || profile.Validate() != nil ||
		!slices.Equal(profile.RequiredReportMasks("Orders"), []string{"email", "Número"}) ||
		!slices.Equal(profile.RequiredReportMasks("contacts"), []string{"phone"}) {
		t.Fatal("keyring migration dropped required masks")
	}
	wire, err := json.Marshal(Connection{Name: "plain"})
	if err != nil || string(wire) != `{"name":"plain"}` {
		t.Fatal("changed configuration of a profile without rules", err)
	}
}
