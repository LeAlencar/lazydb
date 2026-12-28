package catalog

import (
	"cmp"
	"context"
	"errors"
	"slices"

	"github.com/lealencar/lazydb/internal/db"
)

const contextVersion = 1

var ErrBaseline = errors.New("incompatible context snapshot or visibility, start a new snapshot")

// Revision contains only the ordinary context projection. Transport owners
// bind it to the connection and grant before passing it back to Refresh.
type Revision struct {
	Version int `json:"version"`
	Limit   int `json:"limit"`
	Snapshot
}

type Delta struct {
	Version   int           `json:"version"`
	Driver    string        `json:"driver"`
	Schema    string        `json:"schema"`
	Scope     *Scope        `json:"scope,omitempty"`
	Limit     int           `json:"limit"`
	Total     int           `json:"total_tables"`
	State     string        `json:"state"`
	Partial   bool          `json:"partial"`
	Truncated bool          `json:"truncated"`
	Added     []Table       `json:"added,omitempty"`
	Changed   []TableChange `json:"changed,omitempty"`
	Removed   []string      `json:"removed,omitempty"`
}

// Count includes names that left the selection as well as current objects.
func (d Delta) Count() int {
	return len(d.Added) + len(d.Changed) + len(d.Removed)
}

type TableChange struct {
	Table   string                        `json:"table"`
	View    bool                          `json:"is_view"`
	Columns *MemberChanges[Column]        `json:"columns,omitempty"`
	Keys    *MemberChanges[db.ForeignKey] `json:"foreign_keys,omitempty"`
}

type MemberChanges[T any] struct {
	Added   []T      `json:"added,omitempty"`
	Changed []T      `json:"changed,omitempty"`
	Removed []string `json:"removed,omitempty"`
}

// Refresh uses the same scoped traversal as Inspect. Rank before applying
// the limit and canonicalize members without reordering composite key pairs.
func Refresh(ctx context.Context, pool db.Backend, schema, table string, depth, limit int, before *Revision) (Revision, *Delta, error) {
	if schema == "" {
		schema = pool.DefaultSchema()
	}
	if before != nil {
		if before.Version != contextVersion || before.Driver != pool.Driver() || before.Schema != schema || before.Limit != limit ||
			(before.Scope == nil) != (table == "") || before.Scope != nil && *before.Scope != (Scope{table, depth}) {
			return Revision{}, nil, ErrBaseline
		}
	}
	s, err := inspect(ctx, pool, schema, table, depth, limit, true)
	if err != nil {
		return Revision{}, nil, err
	}
	if err := canonicalize(ctx, &s); err != nil {
		return Revision{}, nil, err
	}
	now := Revision{Version: contextVersion, Limit: limit, Snapshot: s}
	if before == nil {
		return now, nil, nil
	}
	d := &Delta{
		Version: contextVersion, Driver: s.Driver, Schema: schema, Scope: s.Scope, Limit: limit, Total: s.Total,
		Truncated: before.Truncated || s.Truncated, Partial: before.Partial || s.Partial,
	}
	// Neither side of an incomplete comparison is evidence of absence.
	// In particular an empty diff here must never mean "unchanged".
	if d.Partial || d.Truncated || before.Total != len(before.Tables) || s.Total != len(s.Tables) {
		d.State, d.Partial = "incomplete", true
		return now, d, nil
	}
	if err := d.compare(ctx, before.Tables, s.Tables); err != nil {
		return Revision{}, nil, err
	}
	return now, d, nil
}

func canonicalize(ctx context.Context, s *Snapshot) error {
	// Check endpoints only where both sides were inspected. A depth-zero
	// snapshot can legitimately point to a table outside the neighborhood.
	canonical := func(name string) string {
		if s.Driver == "sqlite" {
			return sqliteName(name)
		}
		return name
	}
	columns := make(map[string]map[string]bool, len(s.Tables))
	for i := range s.Tables {
		if err := ctx.Err(); err != nil {
			return err
		}
		t := &s.Tables[i]
		name := canonical(t.Table)
		if name == "" || t.Schema != s.Schema || columns[name] != nil || len(t.Columns) == 0 {
			s.Partial = true
		}
		columns[name] = make(map[string]bool, len(t.Columns))
		for _, c := range t.Columns {
			col := canonical(c.Name)
			if col == "" || columns[name][col] {
				s.Partial = true
			}
			columns[name][col] = true
		}
		slices.SortFunc(t.Columns, func(a, b Column) int { return cmp.Compare(a.Name, b.Name) })
		t.Keys = slices.Clone(t.Keys)
		if t.Keys == nil {
			t.Keys = []db.ForeignKey{}
		}
		slices.SortFunc(t.Keys, func(a, b db.ForeignKey) int { return cmp.Compare(a.Name, b.Name) })
	}
	for _, t := range s.Tables {
		if err := ctx.Err(); err != nil {
			return err
		}
		for i, k := range t.Keys {
			if k.Name == "" || i > 0 && t.Keys[i-1].Name == k.Name || k.Schema == "" || k.Table == "" ||
				len(k.Columns) == 0 || len(k.Columns) != len(k.References) {
				s.Partial = true
				continue
			}
			target := columns[canonical(k.Table)]
			if k.Schema == s.Schema && s.Scope == nil && target == nil {
				s.Partial = true
			}
			for j, col := range k.Columns {
				ref := canonical(k.References[j])
				if !columns[canonical(t.Table)][canonical(col)] || ref == "" || k.Schema == s.Schema && target != nil && !target[ref] {
					s.Partial = true
				}
			}
		}
	}
	return ctx.Err()
}

func (d *Delta) compare(ctx context.Context, before, now []Table) error {
	old := make(map[string]Table, len(before))
	for _, t := range before {
		old[t.Table] = t
	}
	lost := false
	for _, t := range now {
		if err := ctx.Err(); err != nil {
			return err
		}
		prev, ok := old[t.Table]
		if !ok {
			d.Added = append(d.Added, t)
			continue
		}
		delete(old, t.Table)
		cols := members(prev.Columns, t.Columns, func(c Column) string { return c.Name }, func(a, b Column) bool { return a == b })
		keys := members(prev.Keys, t.Keys, func(k db.ForeignKey) string { return k.Name }, func(a, b db.ForeignKey) bool {
			return a.Schema == b.Schema && a.Table == b.Table && slices.Equal(a.Columns, b.Columns) && slices.Equal(a.References, b.References)
		})
		if prev.View != t.View || cols != nil || keys != nil {
			d.Changed = append(d.Changed, TableChange{t.Table, t.View, cols, keys})
		}
		if cols != nil && len(cols.Removed) > 0 || keys != nil && len(keys.Removed) > 0 {
			lost = true
		}
	}
	// Server catalogs can silently hide a table, a column or a constraint
	// after REVOKE, even with identical credentials. Never replay old names
	// or claim a drop when the backend cannot distinguish the two.
	if (lost || len(old) > 0) && d.Driver != "sqlite" && d.Driver != "duckdb" {
		return ErrBaseline
	}
	for _, t := range before {
		if _, removed := old[t.Table]; removed {
			d.Removed = append(d.Removed, t.Table)
		}
	}
	switch {
	case d.Count() > d.Limit:
		// A replacement can fit each snapshot but exceed the per-call
		// object limit when both added and removed names are returned.
		d.Added, d.Changed, d.Removed = nil, nil, nil
		d.State, d.Partial, d.Truncated = "incomplete", true, true
	case d.Count() == 0:
		d.State = "unchanged"
	default:
		d.State = "changed"
	}
	return ctx.Err()
}

// Both lists are sorted by exact name. Changed records contain only the
// current definition. Removed members need only their names.
func members[T any](before, now []T, name func(T) string, equal func(T, T) bool) *MemberChanges[T] {
	var changes MemberChanges[T]
	for len(before)+len(now) > 0 {
		switch {
		case len(before) == 0 || len(now) > 0 && name(now[0]) < name(before[0]):
			changes.Added = append(changes.Added, now[0])
			now = now[1:]
		case len(now) == 0 || name(before[0]) < name(now[0]):
			changes.Removed = append(changes.Removed, name(before[0]))
			before = before[1:]
		default:
			if !equal(before[0], now[0]) {
				changes.Changed = append(changes.Changed, now[0])
			}
			before, now = before[1:], now[1:]
		}
	}
	if len(changes.Added)+len(changes.Changed)+len(changes.Removed) == 0 {
		return nil
	}
	return &changes
}
