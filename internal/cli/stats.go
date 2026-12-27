package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/rowdata"
)

var defaultStatsMetrics = []string{"row_count", "null_count", "empty_count", "invalid_count", "numeric_count", "min", "max", "sum", "mean"}
var statsMetrics = slices.Concat(defaultStatsMetrics, []string{"distribution"})

func statsGuide() any {
	return map[string]any{
		"source":          "stats reads stdin or --file offline, with the same formats and input bounds as render",
		"query":           "stats query [SQL] streams one read-only statement from an argument, --file or stdin",
		"outputs":         []string{"table", "json"},
		"columns":         "All by default. Repeat --column for exact, unique labels in output order. --mask omits matching columns entirely.",
		"metrics":         statsMetrics,
		"default_metrics": defaultStatsMetrics,
		"numeric":         fmt.Sprintf("Signed decimal text up to %d bytes with optional e/E and up to three exponent digits. Exact decimal strings, fractions for recurring means, null without numbers.", rowdata.MaxNumberBytes),
		"distribution":    fmt.Sprintf("First %d distinct non-NULL spellings up to %d bytes, with exact counts and other_count. Exposes values.", rowdata.MaxBuckets, rowdata.MaxBucketBytes),
		"limit":           "All rows by default. A positive --limit caps rows summarized. Check truncated for a partial result.",
		"result":          []string{"row_count", "truncated", "columns[].name", "columns[].metrics"},
	}
}

type statsOptions struct {
	columns, metrics []string
}

func (o *statsOptions) validate() error {
	for i, col := range o.columns {
		if col == "" || slices.Contains(o.columns[:i], col) {
			return errors.New("supply distinct, nonempty --column labels")
		}
	}
	if len(o.metrics) == 0 {
		o.metrics = defaultStatsMetrics
		return nil
	}
	var metrics []string
	for _, list := range o.metrics {
		for name := range strings.SplitSeq(list, ",") {
			name = strings.TrimSpace(name)
			if !slices.Contains(statsMetrics, name) || slices.Contains(metrics, name) {
				return fmt.Errorf("choose distinct --metrics from %s", strings.Join(statsMetrics, ", "))
			}
			metrics = append(metrics, name)
		}
	}
	o.metrics = metrics
	return nil
}

// StreamRead emits the column labels even for an empty query. Validate all
// selections before processing the first batch and print only after success.
func (p printer) stats(ctx context.Context, o options, read func(func(*db.QueryResult) error) (bool, error)) int {
	var stats *rowdata.Stats
	var selectionErr error
	truncated, err := read(func(batch *db.QueryResult) error {
		if stats == nil {
			hidden, err := o.mask.Match(batch.Columns)
			if err != nil {
				selectionErr = err
				return err
			}
			stats, selectionErr = rowdata.NewStats(batch.Columns, o.stats.columns, o.stats.metrics, hidden)
			if selectionErr != nil {
				return selectionErr
			}
		}
		return stats.Add(ctx, batch)
	})
	if selectionErr != nil {
		return report(p.err, p.machine, 2, selectionErr)
	}
	if err != nil {
		// Driver errors can contain SQL or data from masked columns.
		if ctx.Err() != nil {
			err = ctx.Err()
		} else if len(o.maskArgs) > 0 {
			err = errors.New("stats query failed, check the read-only SQL")
		}
		return report(p.err, p.machine, 1, err)
	}
	result := stats.Result(truncated)
	p.audit.Result(result.RowCount, truncated)
	if p.machine {
		err = json.NewEncoder(p.out).Encode(result)
	} else {
		err = p.statsTable(result, o.stats.metrics)
	}
	if err != nil {
		return report(p.err, p.machine, 1, err)
	}
	return 0
}

func (p printer) statsTable(result rowdata.StatsResult, metrics []string) error {
	data := &db.QueryResult{Columns: []string{"Column"}, Numeric: []bool{false}}
	dist := &db.QueryResult{Columns: []string{"Column", "Distribution", "Count"}, Numeric: []bool{false, false, true}}
	for _, metric := range metrics {
		if metric != "distribution" {
			header := strings.TrimSuffix(metric, "_count")
			if metric == "row_count" {
				header = "rows"
			}
			data.Columns = append(data.Columns, header)
			data.Numeric = append(data.Numeric, true)
		}
	}
	for _, column := range result.Columns {
		row := []string{column.Name}
		nulls := []bool{false}
		for _, metric := range metrics {
			value := column.Metrics[metric]
			if d, ok := value.(*rowdata.Distribution); ok {
				for _, bucket := range d.Values {
					dist.Rows = append(dist.Rows, []string{column.Name, strconv.Quote(bucket.Value), strconv.Itoa(bucket.Count)})
				}
				dist.Rows = append(dist.Rows, []string{column.Name, "other", strconv.Itoa(d.OtherCount)})
				continue
			}
			row = append(row, fmt.Sprint(value))
			nulls = append(nulls, value == nil)
		}
		if len(row) > 1 {
			data.Rows = append(data.Rows, row)
			data.Nulls = append(data.Nulls, nulls)
		}
	}
	for _, table := range []*db.QueryResult{data, dist} {
		if len(table.Rows) != 0 {
			if err := p.table(table); err != nil {
				return err
			}
		}
	}
	status := "complete"
	if result.Truncated {
		status = "truncated"
	}
	_, err := fmt.Fprintf(p.out, "%s · %s\n", db.RowCountLabel(result.RowCount), status)
	return err
}
