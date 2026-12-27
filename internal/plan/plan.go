// Package plan inspects estimated query plans for the SQL editor and CLI.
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

// CheckDriver lets callers reject an unsupported target before opening it.
func CheckDriver(driver string) error {
	if driver != "sqlite" && driver != "postgres" {
		return fmt.Errorf("query plans are unavailable for %s (supported: SQLite and PostgreSQL)", render.Cell(driver))
	}
	return nil
}

// Both presentations use the same fixed EXPLAIN options and read-only query
// path, even when the editor connection allows writes.
func read(ctx context.Context, b db.Backend, statement string, structured bool) (*db.QueryResult, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if b == nil {
		return nil, errors.New("connect to a database to inspect a query plan")
	}
	driver := b.Driver()
	if err := CheckDriver(driver); err != nil {
		return nil, err
	}
	prefix := "EXPLAIN QUERY PLAN "
	if driver == "postgres" {
		prefix = "EXPLAIN (FORMAT TEXT, COSTS TRUE) "
		if structured {
			prefix = "EXPLAIN (FORMAT JSON, COSTS TRUE) "
		}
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
	return result, nil
}

// Inspect returns terminal-safe tree lines.
func Inspect(ctx context.Context, b db.Backend, statement string) ([]string, error) {
	result, err := read(ctx, b, statement, false)
	if err != nil {
		return nil, err
	}
	var lines []string
	if b.Driver() == "sqlite" {
		nodes, err := sqliteTree(result)
		if err != nil {
			return nil, err
		}
		lines = appendSQLiteLines(make([]string, 0, len(result.Rows)), nodes, "")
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

type sqliteNode struct {
	ID       int          `json:"id"`
	Parent   int          `json:"parent"`
	Detail   string       `json:"detail"`
	Children []sqliteNode `json:"children,omitempty"`
}

// SQLite supplies (id, parent, auxiliary, detail). Group by parent without
// assuming contiguous IDs or parsing version-dependent detail strings.
func sqliteTree(result *db.QueryResult) ([]sqliteNode, error) {
	children := make(map[int][]sqliteNode)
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
		children[parent] = append(children[parent], sqliteNode{ID: id, Parent: parent, Detail: row[3]})
	}

	var collect func(int) []sqliteNode
	collect = func(parent int) []sqliteNode {
		nodes := children[parent]
		delete(children, parent)
		for i := range nodes {
			nodes[i].Children = collect(nodes[i].ID)
		}
		return nodes
	}
	roots := collect(0)
	if len(children) != 0 { // orphaned nodes or cycles
		return nil, errMalformed
	}
	return roots, nil
}

func appendSQLiteLines(lines []string, nodes []sqliteNode, indent string) []string {
	for i, node := range nodes {
		branch, next := "├─ ", "│  "
		if i == len(nodes)-1 {
			branch, next = "└─ ", "   "
		}
		lines = append(lines, indent+branch+render.Cell(node.Detail))
		if len(node.Children) > 0 {
			lines = appendSQLiteLines(lines, node.Children, indent+next)
		}
	}
	return lines
}
