package secretref

import (
	"regexp"
	"strings"
)

var opName = regexp.MustCompile(`^[A-Za-z0-9_. -]+$`)

func validOPName(part string) bool {
	return opName.MatchString(part) && strings.TrimSpace(part) == part && part != "." && part != ".."
}

func validOPPath(ref string, count int) bool {
	path, ok := strings.CutPrefix(ref, "op://")
	if !ok || len(ref) > 4096 || strings.Count(path, "/") != count-1 {
		return false
	}
	for part := range strings.SplitSeq(path, "/") {
		if !validOPName(part) {
			return false
		}
	}
	return true
}

func opArgs(ref string) ([]string, error) {
	if !validOPPath(ref, 3) {
		return nil, errReference
	}
	return []string{"read", ref}, nil
}
