// Package plan inspects estimated query plans for the SQL editor.
package plan

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/render"
)

const maxLines = 10000

var errMalformed = errors.New("unexpected EXPLAIN result")

// Inspect returns terminal-safe tree lines. Always use the read-only query
// path, even when the editor connection allows writes.
func Inspect(ctx context.Context, b db.Backend, statement string) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if b == nil {
		return nil, errors.New("connect to a database to inspect a query plan")
	}
	driver := b.Driver()
	var prefix string
	switch driver {
	case "sqlite":
		prefix = "EXPLAIN QUERY PLAN "
	case "postgres":
		prefix = "EXPLAIN (FORMAT TEXT, COSTS TRUE) "
	default:
		return nil, fmt.Errorf("query plans are unavailable for %s (supported: SQLite and PostgreSQL)", render.Cell(driver))
	}
	query, err := singleQuery(statement, driver)
	if err != nil {
		return nil, err
	}
	result, err := b.ReadQuery(ctx, prefix+query, maxLines)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return nil, ctxErr
	}
	if err != nil {
		return nil, fmt.Errorf("EXPLAIN: %w", err)
	}
	if result == nil || len(result.Rows) == 0 {
		return nil, errors.New("EXPLAIN returned no plan")
	}

	var lines []string
	if driver == "sqlite" {
		lines, err = sqliteTree(result)
		if err != nil {
			return nil, err
		}
	} else {
		// PostgreSQL already returns an indented tree. Keep continuation
		// lines (filters, join conditions, etc.) and all estimate digits.
		lines = make([]string, 0, len(result.Rows))
		for i, row := range result.Rows {
			if len(row) != 1 || result.IsNull(i, 0) {
				return nil, errMalformed
			}
			lines = append(lines, render.Cell(row[0]))
		}
	}
	if result.Truncated {
		lines = append(lines, "… plan truncated")
	}
	return lines, nil
}

// SQLite supplies (id, parent, auxiliary, detail). Group by parent without
// assuming contiguous IDs or parsing version-dependent detail strings.
func sqliteTree(result *db.QueryResult) ([]string, error) {
	type node struct {
		id     int
		detail string
	}
	children := make(map[int][]node)
	seen := make(map[int]bool)
	for i, row := range result.Rows {
		if len(row) != 4 || result.IsNull(i, 0) || result.IsNull(i, 1) || result.IsNull(i, 3) {
			return nil, errMalformed
		}
		id, idErr := strconv.Atoi(row[0])
		parent, parentErr := strconv.Atoi(row[1])
		if idErr != nil || parentErr != nil || id <= 0 || seen[id] {
			return nil, errMalformed
		}
		seen[id] = true
		children[parent] = append(children[parent], node{id, render.Cell(row[3])})
	}

	lines := make([]string, 0, len(result.Rows))
	var walk func(int, string)
	walk = func(parent int, indent string) {
		for i, child := range children[parent] {
			branch, next := "├─ ", "│  "
			if i == len(children[parent])-1 {
				branch, next = "└─ ", "   "
			}
			lines = append(lines, indent+branch+child.detail)
			if len(children[child.id]) > 0 {
				walk(child.id, indent+next)
			}
		}
	}
	walk(0, "")
	if len(lines) != len(result.Rows) {
		return nil, errMalformed
	}
	return lines, nil
}
