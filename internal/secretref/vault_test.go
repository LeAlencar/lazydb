package secretref

import (
	"slices"
	"strings"
	"testing"
)

func TestVaultArgs(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	t.Setenv("VAULT_ADDR", "https://synthetic.invalid")
	t.Setenv("VAULT_TOKEN", "synthetic-token")

	for _, tt := range []struct {
		ref  string
		want []string
	}{
		{
			"vault://secret/orders#database_url",
			[]string{"kv", "get", "-mount=secret", "-field=database_url", "orders"},
		},
		{
			"vault://Team_KV-2/Acme.v1/2026/_reader#Database.URL",
			[]string{"kv", "get", "-mount=Team_KV-2", "-field=Database.URL", "Acme.v1/2026/_reader"},
		},
	} {
		got, err := vaultArgs(tt.ref)
		if err != nil || !slices.Equal(got, tt.want) {
			t.Errorf("vaultArgs(%q) = %q, %v, want %q", tt.ref, got, err, tt.want)
		}
	}
}

func TestVaultArgsRejectsInvalidReferences(t *testing.T) {
	for _, tt := range []struct{ name, ref string }{
		{"empty", ""},
		{"wrong provider", "op://kv/orders#url"},
		{"wrong case", "Vault://kv/orders#url"},
		{"missing mount", "vault:///orders#url"},
		{"missing path", "vault://kv#url"},
		{"empty path", "vault://kv/#url"},
		{"missing field", "vault://kv/orders"},
		{"empty field", "vault://kv/orders#"},
		{"duplicate field", "vault://kv/orders#url#other"},
		{"nested field", "vault://kv/orders#url/other"},
		{"absolute path", "vault://kv//orders#url"},
		{"empty segment", "vault://kv/apps//orders#url"},
		{"trailing slash", "vault://kv/orders/#url"},
		{"relative path", "vault://kv/./orders#url"},
		{"parent segment", "vault://kv/apps/../orders#url"},
		{"backslash", `vault://kv/apps\orders#url`},
		{"encoded separator", "vault://kv/apps%2Forders#url"},
		{"encoded flag", "vault://kv/%2Dhelp#url"},
		{"credentials", "vault://reader:synthetic-token@kv/orders#url"},
		{"port", "vault://kv:8200/orders#url"},
		{"query", "vault://kv/orders?token=synthetic-token#url"},
		{"field option", "vault://kv/orders#url?version=1"},
		{"mount flag", "vault://-address/orders#url"},
		{"path flag", "vault://kv/-output-curl-string#url"},
		{"nested flag", "vault://kv/apps/--help#url"},
		{"field flag", "vault://kv/orders#-format"},
		{"stdin", "vault://kv/-#url"},
		{"file", "vault://kv/@orders#url"},
		{"extra argument", "vault://kv/orders -namespace=other#url"},
		{"shell command", "vault://kv/$(id)#url"},
		{"shell separator", "vault://kv/orders#url;echo"},
		{"leading space", " vault://kv/orders#url"},
		{"trailing newline", "vault://kv/orders#url\n"},
		{"control", "vault://kv/orders\x00#url"},
		{"non-ASCII", "vault://kv/ordérs#url"},
		{"invalid UTF-8", "vault://kv/orders#url\xff"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			checkInvalidVaultRef(t, tt.ref)
		})
	}
}

func TestVaultArgsLengthLimit(t *testing.T) {
	key := strings.Repeat("a", maxVaultRefLen-len("vault://kv/#url"))
	got, err := vaultArgs("vault://kv/" + key + "#url")
	if err != nil || len(got) != 5 || got[4] != key {
		t.Fatal("expected the complete key at the reference length limit")
	}
	checkInvalidVaultRef(t, "vault://kv/"+key+"a#url")
}

func checkInvalidVaultRef(t *testing.T, ref string) {
	t.Helper()
	got, err := vaultArgs(ref)
	if got != nil || err == nil || err.Error() != "invalid Vault KV reference" {
		t.Fatal("expected no arguments and a fixed error without reference details")
	}
}

func TestVaultProvider(t *testing.T) {
	t.Setenv("VAULT_TOKEN", "synthetic-token")
	checkProvider(t, "vault://secret/clients/acme/orders#database_url", "kv get -mount=secret -field=database_url clients/acme/orders")
}
