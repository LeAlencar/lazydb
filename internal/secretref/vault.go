package secretref

import (
	"errors"
	"regexp"
	"strings"
)

const maxVaultRefLen = 4096

var (
	vaultName   = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]*$`)
	errVaultRef = errors.New("invalid Vault KV reference")
)

// vaultArgs validates a reference offline and returns arguments for the vault
// executable. Keep names literal: decoding or cleaning paths could select a
// different secret. The arguments contain private metadata and must not be logged.
func vaultArgs(ref string) ([]string, error) {
	rest, ok := strings.CutPrefix(ref, "vault://")
	if !ok || len(ref) > maxVaultRefLen {
		return nil, errVaultRef
	}
	mount, target, _ := strings.Cut(rest, "/")
	key, field, _ := strings.Cut(target, "#")
	if !vaultName.MatchString(mount) || !vaultName.MatchString(field) {
		return nil, errVaultRef
	}
	for segment := range strings.SplitSeq(key, "/") {
		if !vaultName.MatchString(segment) {
			return nil, errVaultRef
		}
	}
	return []string{"kv", "get", "-mount=" + mount, "-field=" + field, key}, nil
}
