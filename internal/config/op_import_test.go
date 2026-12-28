package config

import (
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
