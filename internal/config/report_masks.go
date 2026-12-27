package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

var reportName = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_-]{0,63}$`)

// ValidReportName is shared by profile rules and the saved template store.
func ValidReportName(name string) bool {
	return reportName.MatchString(name) && filepath.IsLocal(name+".sql")
}

// Keep Connection comparable and its rules immutable. The value wrapper lets
// UnmarshalJSON distinguish a missing field from an explicit null.
type reportMasks struct {
	byReport *map[string][]string
}

// RequiredReportMasks returns a private copy of the required output labels.
// Match report names case-insensitively so a different spelling on a
// case-insensitive filesystem cannot open the same SQL without its masks.
func (c Connection) RequiredReportMasks(report string) []string {
	if c.ReportMasks.byReport != nil {
		for name, labels := range *c.ReportMasks.byReport {
			if strings.EqualFold(name, report) {
				return slices.Clone(labels)
			}
		}
	}
	return nil
}

func (m reportMasks) MarshalJSON() ([]byte, error) {
	return json.Marshal(m.byReport)
}

// Read the keys individually. A repeated field or report must never silently
// replace an earlier rule. Keep all configured values out of diagnostics.
func (m *reportMasks) UnmarshalJSON(raw []byte) error {
	invalid := errors.New("invalid required_report_masks, use unique report names with nonempty arrays of column labels")
	d := json.NewDecoder(bytes.NewReader(raw))
	if first, err := d.Token(); err != nil || first != json.Delim('{') || m.byReport != nil || !utf8.Valid(raw) {
		return invalid
	}
	rules := make(map[string][]string)
	seen := make(map[string]bool)
	for d.More() {
		key, err := d.Token()
		name, ok := key.(string)
		if err != nil || !ok || !ValidReportName(name) || seen[strings.ToLower(name)] {
			return invalid
		}
		seen[strings.ToLower(name)] = true
		var labels []string
		if d.Decode(&labels) != nil || len(labels) == 0 {
			return invalid
		}
		for i, label := range labels {
			if !validName(label) || strings.ContainsAny(label, ",\uFFFD") {
				return invalid
			}
			labels[i] = strings.TrimSpace(label)
		}
		rules[name] = labels
	}
	if _, err := d.Token(); err != nil || len(rules) == 0 {
		return invalid
	}
	m.byReport = &rules
	return nil
}
