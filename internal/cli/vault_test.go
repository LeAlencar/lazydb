package cli

import "testing"

const (
	vaultTestRef  = "vault://secret/clients/acme/orders#database_url"
	vaultTestCall = "kv get -mount=secret -field=database_url clients/acme/orders"
)

func TestVaultCLI(t *testing.T) {
	t.Setenv("VAULT_TOKEN", "synthetic-token")
	checkProviderCLI(t, vaultTestRef, vaultTestCall)
}

func TestVaultPostgres(t *testing.T) {
	t.Setenv("VAULT_TOKEN", "synthetic-token")
	checkProviderPostgres(t, vaultTestRef, vaultTestCall)
}
