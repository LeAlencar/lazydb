package secretref

import (
	"errors"
	"regexp"
)

// bw get treats anything other than a hyphenated UUID as a vault search.
var bitwardenRef = regexp.MustCompile(`^bw://([0-9A-Fa-f]{8}(?:-[0-9A-Fa-f]{4}){3}-[0-9A-Fa-f]{12})/password$`)

// bitwardenArgs validates the reference offline. The bw CLI reads BW_SESSION
// from its environment, so only the item ID varies in the argument list.
func bitwardenArgs(ref string) ([]string, error) {
	match := bitwardenRef.FindStringSubmatch(ref)
	if match == nil {
		return nil, errors.New("expected bw://<item-uuid>/password")
	}
	return []string{"get", "password", match[1], "--raw", "--nointeraction"}, nil
}
