package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/errcode"
	"github.com/lealencar/lazydb/internal/export"
	"github.com/lealencar/lazydb/internal/plan"
	"github.com/lealencar/lazydb/internal/rowdata"
	"github.com/spf13/pflag"
)

const queryDiffTiming = "Independent reads run on --from first, then --to. Data can change between reads."

type queryDiffSide struct {
	Connection string `json:"connection"`
	Production bool   `json:"production"`
	Driver     string `json:"driver"`
	RowCount   int    `json:"row_count"`
}

type queryDiffResult struct {
	From          queryDiffSide `json:"from"`
	To            queryDiffSide `json:"to"`
	Limit         int           `json:"limit"`
	MaxBytes      int           `json:"max_bytes"`
	MaskedColumns []int         `json:"masked_columns"`
	ReadTiming    string        `json:"read_timing"`
	rowdata.Diff
}

// Keep "diff query AFTER" available for an offline file named query.
func isQueryDiff(f *pflag.FlagSet) bool {
	return f.Arg(0) == "diff" && f.Arg(1) == "query" && f.NArg() == 2
}

func (o options) validateQueryDiff(f *pflag.FlagSet) error {
	var extra bool
	f.Visit(func(flag *pflag.Flag) {
		switch flag.Name {
		case "from", "to", "key", "file", "mask", "limit", "timeout", "json", "format":
		default:
			extra = true
		}
	})
	if extra || config.ValidateConnectionName(o.from) != nil || config.ValidateConnectionName(o.to) != nil ||
		o.from == o.to || len(o.keys) == 0 || f.Changed("file") && o.file == "" ||
		o.format != "" && o.format != "json" && o.format != "table" {
		return errors.New("usage: lazydb diff query --from NAME --to NAME --key COLUMN [-f PATH] with two distinct saved connections and SQL from a file or stdin")
	}
	if o.timeout <= 0 || o.limit < 1 || o.limit > export.DisplayMaxRows {
		return fmt.Errorf("diff query requires a positive --timeout and --limit between 1 and %d", export.DisplayMaxRows)
	}
	for i, name := range o.keys {
		if i >= export.DisplayMaxColumns || strings.TrimSpace(name) == "" || len(name) > export.DisplayMaxLabelBytes || slices.Contains(o.keys[:i], name) {
			return errors.New("diff query requires distinct, nonempty --key columns within the column and label limits")
		}
	}
	return nil
}

func (p printer) diffQuery(ctx context.Context, o options, sql string) int {
	fail := func(code int, err error) int {
		if ctx.Err() != nil {
			return report(p.err, p.machine, 1, ctx.Err())
		}
		return report(p.err, p.machine, code, err)
	}
	// Reject writes before resolving secrets. Check the actual dialects
	// again once both exact names have been found in the same config.
	if !plan.IsQuery(sql, "postgres") && !plan.IsQuery(sql, "sqlite") {
		return fail(2, errors.New("diff query requires one read-only SELECT or VALUES query, optionally with WITH"))
	}
	cfg, err := config.Load()
	if err != nil {
		return fail(1, errcode.InvalidProfile.New("cannot load saved connections"))
	}
	sides := [2]string{"--from", "--to"}
	var profiles [2]config.Connection
	for i, name := range []string{o.from, o.to} {
		index, err := cfg.Find(name)
		if err != nil || cfg.Connections[index].Validate() != nil {
			return fail(2, errcode.InvalidProfile.New(sides[i]+": expected one valid, exact saved connection name"))
		}
		profiles[i] = cfg.Connections[index]
	}
	var dsns [2]string
	for i, profile := range profiles {
		dsns[i], err = profile.ResolveDSNContext(ctx)
		if err != nil || dsns[i] == "" {
			return fail(1, errcode.InvalidProfile.New(sides[i]+": cannot resolve saved connection"))
		}
		if !queryForDSN(sql, dsns[i]) {
			return fail(2, fmt.Errorf("%s: expected one read-only query for this driver", sides[i]))
		}
	}

	result := queryDiffResult{Limit: o.limit, MaxBytes: export.DisplayMaxBytes, ReadTiming: queryDiffTiming}
	var inputs [2]*db.QueryResult
	for i, side := range []*queryDiffSide{&result.From, &result.To} {
		inputs[i], *side, err = readDiffSide(ctx, profiles[i], dsns[i], sql, o.limit)
		if err != nil {
			return fail(1, fmt.Errorf("%s: %w", sides[i], err))
		}
	}
	// The limit bounds each read. Retain all differences between those
	// samples, including both unmatched groups if both reads were partial.
	diff, err := rowdata.Compare(ctx, inputs[0], inputs[1], o.keys, 0)
	if err != nil {
		return fail(2, err)
	}
	result.MaskedColumns, err = o.mask.RedactDiff(diff)
	if err != nil {
		return fail(2, err)
	}
	if ctx.Err() != nil {
		return fail(1, ctx.Err())
	}
	result.Diff = *diff
	p.audit.Result(diff.RowCount, diff.Truncated)
	if p.machine {
		err = json.NewEncoder(p.out).Encode(result)
	} else {
		err = p.printQueryDiff(result)
	}
	if err != nil {
		return fail(1, errcode.Redact(err, "cannot write query comparison"))
	}
	return 0
}

// Close the first pool before opening the second. Never forward a driver
// error or publish the successful side alone.
func readDiffSide(ctx context.Context, c config.Connection, dsn, sql string, limit int) (*db.QueryResult, queryDiffSide, error) {
	var side queryDiffSide
	pool, err := db.OpenWithSSH(ctx, dsn, true, c.SSH)
	if err != nil {
		return nil, side, errcode.Classify(err, errcode.ConnectionFailed).New("cannot open saved connection")
	}
	closePool := sync.OnceFunc(pool.Close)
	defer closePool()
	if c.SSH != nil {
		stop := context.AfterFunc(ctx, closePool)
		defer stop()
	}
	// Compare original keys and cells. Masking before the comparison could
	// create duplicate keys or conceal a real change.
	data, err := export.ReadBounded(ctx, pool, sql, limit, export.Mask{})
	if err != nil {
		return nil, side, errcode.Redact(err, "cannot read query result, check SQL, permissions and size limits")
	}
	side = queryDiffSide{Connection: c.Name, Production: c.Production, Driver: pool.Driver(), RowCount: len(data.Rows)}
	return data, side, nil
}

func (p printer) printQueryDiff(d queryDiffResult) error {
	var summary strings.Builder
	for i, side := range []queryDiffSide{d.From, d.To} {
		fmt.Fprintf(&summary, "%s %q · %s · production=%t · %s (limit %d)\n",
			[]string{"From", "To"}[i], side.Connection, side.Driver, side.Production, db.RowCountLabel(side.RowCount), d.Limit)
	}
	fmt.Fprintln(&summary, diffSummary(&d.Diff))
	fmt.Fprintln(&summary, d.ReadTiming)
	if len(d.MaskedColumns) > 0 {
		fmt.Fprint(&summary, "Masked columns")
		for _, i := range d.MaskedColumns {
			fmt.Fprintf(&summary, " %q", d.Columns[i])
		}
		fmt.Fprintln(&summary)
	}
	if _, err := fmt.Fprint(p.out, summary.String()); err != nil || d.RowCount == 0 {
		return err
	}
	return p.table(diffTable(&d.Diff))
}
