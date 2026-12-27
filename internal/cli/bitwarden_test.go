package cli

import "testing"

const (
	bitwardenTestRef  = "bw://a1b2c3d4-5e6f-4789-abcd-0123456789ef/password"
	bitwardenTestCall = "get password a1b2c3d4-5e6f-4789-abcd-0123456789ef --raw --nointeraction"
)

func TestBitwardenCLI(t *testing.T) {
	t.Setenv("BW_SESSION", "synthetic-session")
	checkProviderCLI(t, bitwardenTestRef, bitwardenTestCall)
}

func TestBitwardenPostgres(t *testing.T) {
	t.Setenv("BW_SESSION", "synthetic-session")
	checkProviderPostgres(t, bitwardenTestRef, bitwardenTestCall)
}
