// Package objectsearch searches visible database object names using catalog metadata.
package objectsearch

import (
	"cmp"
	"context"
	"errors"
	"math"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/lealencar/lazydb/internal/db"
	"github.com/sahilm/fuzzy"
)

// Match identifies an object and its owning relation. Table and Name are equal
// for tables and views.
type Match struct {
	Kind   string `json:"kind"`
	Schema string `json:"schema"`
	Table  string `json:"table"`
	Name   string `json:"name"`
}

type Result struct {
	Matches   []Match `json:"matches"`
	Truncated bool    `json:"truncated"` // More matches were found than returned.
	Partial   bool    `json:"partial"`   // Some column or index metadata was skipped.
}

// Each relation needs two additional catalog lookups, regardless of the number
// of matches. Keep that work independent of the requested result limit.
const detailLimit = 100

type ranked struct {
	Match
	score int
}

func score(term, name string) (int, bool) {
	if strings.EqualFold(term, name) {
		return math.MaxInt, true
	}
	hits := fuzzy.FindNoSort(term, []string{name})
	if len(hits) == 0 {
		return 0, false
	}
	return hits[0].Score, true
}

// Find searches all visible schemas when schema is empty. Listing relations is
// required, but an individual metadata failure still leaves other names usable.
func Find(ctx context.Context, b db.Backend, schema, term string, limit int) (Result, error) {
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	term = strings.TrimSpace(term)
	if term == "" || limit < 1 {
		return Result{}, errors.New("search requires a term and a positive limit")
	}
	tables, err := b.ListTables(ctx, schema)
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	if err != nil {
		return Result{}, err
	}

	result := Result{Partial: len(tables) > detailLimit}
	var best []ranked
	keepBest := func() {
		// Preserve catalog order on ties, including across batches.
		slices.SortStableFunc(best, func(a, b ranked) int {
			return cmp.Compare(b.score, a.score)
		})
		if len(best) > limit {
			result.Truncated = true
			best = best[:limit]
		}
	}
	// Even with case folding, each matched rune requires at least one byte.
	minBytes := utf8.RuneCountInString(term)
	add := func(t db.TableInfo, kind, name string) {
		if len(name) < minBytes {
			return
		}
		if n, ok := score(term, name); ok {
			best = append(best, ranked{Match{kind, t.Schema, t.Name, name}, n})
			// Bound retained candidates without losing late exact matches.
			if len(best) >= 2*limit {
				keepBest()
			}
		}
	}
	for _, t := range tables {
		if err := ctx.Err(); err != nil {
			return Result{}, err
		}
		kind := "table"
		if t.IsView {
			kind = "view"
		}
		add(t, kind, t.Name)
	}
	checkLookup := func(err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return err
		}
		if err != nil {
			result.Partial = true
		}
		return nil
	}
	for _, t := range tables[:min(len(tables), detailLimit)] {
		if err := ctx.Err(); err != nil {
			return Result{}, err
		}
		cols, err := b.DescribeTable(ctx, t.Schema, t.Name)
		if err := checkLookup(err); err != nil {
			return Result{}, err
		}
		for _, col := range cols {
			add(t, "column", col.Name)
		}
		if err := ctx.Err(); err != nil {
			return Result{}, err
		}
		indexes, err := b.ListIndexes(ctx, t.Schema, t.Name)
		if err := checkLookup(err); err != nil {
			return Result{}, err
		}
		for _, index := range indexes {
			add(t, "index", index.Name)
		}
	}
	keepBest()
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	result.Matches = make([]Match, len(best))
	for i, hit := range best {
		result.Matches[i] = hit.Match
	}
	return result, nil
}
