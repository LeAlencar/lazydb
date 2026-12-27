package secretref

import (
	"regexp"
	"strings"
)

var opName = regexp.MustCompile(`^[A-Za-z0-9_. -]+$`)

func opArgs(ref string) ([]string, error) {
	path, ok := strings.CutPrefix(ref, "op://")
	parts := strings.Split(path, "/")
	if !ok || len(parts) != 3 {
		return nil, errReference
	}
	for _, part := range parts {
		if !opName.MatchString(part) || strings.TrimSpace(part) != part || part == "." || part == ".." {
			return nil, errReference
		}
	}
	return []string{"read", ref}, nil
}
