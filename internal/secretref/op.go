package secretref

import (
	"context"
	"regexp"
	"strings"
)

var opName = regexp.MustCompile(`^[A-Za-z0-9_. -]+$`)

func validOP(ref string) bool {
	parts := strings.Split(strings.TrimPrefix(ref, "op://"), "/")
	if len(parts) != 3 {
		return false
	}
	for _, part := range parts {
		if !opName.MatchString(part) || strings.TrimSpace(part) != part || part == "." || part == ".." {
			return false
		}
	}
	return true
}

func readOP(ctx context.Context, ref string) (string, error) {
	// Require an existing session or unattended credentials. Never launch
	// desktop approval, a sign-in flow or a cached read from an agent.
	return run(ctx, "op", []string{"read", ref},
		"OP_BIOMETRIC_UNLOCK_ENABLED=false", "OP_CACHE=false", "OP_DEBUG=false")
}
