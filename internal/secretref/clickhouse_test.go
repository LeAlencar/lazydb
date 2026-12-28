package secretref

import (
	"net/url"
	"testing"
)

func TestClickHouseFieldMapping(t *testing.T) {
	m := testFields()
	m.Driver = "clickhouse"
	m.PortField = ""
	if err := m.Validate(); err != nil {
		t.Fatal(err)
	}
	raw, err := m.serverURL("analytics.invalid", "8443", "Sales Q1", "user@team", "private?#")
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "clickhouse" || u.Host != "analytics.invalid:8443" || u.Path != "/Sales Q1" || u.User.Username() != "user@team" || u.RawQuery != "" {
		t.Fatal("unexpected mapped ClickHouse URL")
	}
	if _, err := m.serverURL("analytics.invalid", "8443", "Sales/Q1", "user", "password"); err == nil {
		t.Fatal("accepted an invalid database")
	}
}
