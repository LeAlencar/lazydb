package schedule

import (
	"context"
	"strings"
)

// TemplateReferences returns only schedule names. Like List, this covers
// enabled and paused definitions across profiles, without preparing a run.
func TemplateReferences(ctx context.Context, report string, presets []string) ([]string, error) {
	matches := make(map[string]bool, len(presets))
	for _, name := range presets {
		matches[strings.ToLower(name)] = true
	}
	var names []string
	err := visit(ctx, func(s *state) error {
		d := s.Definition
		if strings.EqualFold(d.Report, report) || matches[strings.ToLower(d.Preset)] {
			names = append(names, s.Name)
		}
		return nil
	})
	return names, err
}
