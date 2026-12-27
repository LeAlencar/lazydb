package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/plan"
)

func explainGuide() any {
	return map[string]any{
		"read_only": true,
		"analyze":   false,
		"drivers":   []string{"sqlite", "postgres"},
		"input":     "One SELECT or VALUES, optionally with read-only WITH, from an argument, --file or stdin",
		"result":    []string{"driver", "plan", "truncated"},
		"sqlite":    "Root operators with id, parent, detail and optional children",
		"postgres":  "Native EXPLAIN JSON array with Plan, nested Plans and estimated costs",
	}
}

// Check known URL schemes before opening a network connection or SSH tunnel.
// Leave aliases and libpq strings to the usual driver routing.
func checkExplainTarget(dsn string) error {
	scheme, _, _ := strings.Cut(dsn, ":")
	for _, engine := range config.Engines {
		if strings.EqualFold(engine.ID, scheme) {
			return plan.CheckDriver(engine.ID)
		}
	}
	return nil
}

func (p printer) explain(ctx context.Context, pool db.Backend, sql string) error {
	if p.machine {
		estimate, err := plan.InspectJSON(ctx, pool, sql)
		if err != nil {
			return err
		}
		return json.NewEncoder(p.out).Encode(estimate)
	}
	lines, err := plan.Inspect(ctx, pool, sql)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(p.out, strings.Join(lines, "\n"))
	return err
}
