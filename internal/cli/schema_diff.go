package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/lealencar/lazydb/internal/catalog"
	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/render"
	"github.com/spf13/pflag"
)

func (o options) validateSchemaDiff(f *pflag.FlagSet) error {
	var extra bool
	f.Visit(func(flag *pflag.Flag) {
		switch flag.Name {
		case "from", "to", "format", "json", "timeout":
		default:
			extra = true
		}
	})
	if extra || f.Arg(0) != "diff" || f.NArg() != 1 || config.ValidateConnectionName(o.from) != nil ||
		config.ValidateConnectionName(o.to) != nil || o.timeout <= 0 || (o.format != "" && o.format != "json" && o.format != "table") {
		return errors.New("usage: lazydb diff --from NAME --to NAME [--timeout DURATION] [--json | --format table]")
	}
	return nil
}

func (p printer) diffSchemas(ctx context.Context, o options) int {
	fail := func(code int, err error) int { return report(p.err, p.machine, code, err) }
	cfg, err := config.Load()
	if err != nil {
		return fail(1, errors.New("cannot load saved connections"))
	}
	var profiles [2]config.Connection
	for i, name := range []string{o.from, o.to} {
		index, err := cfg.Find(name)
		if err != nil {
			return fail(2, err)
		}
		profiles[i] = cfg.Connections[index]
	}
	ctx, cancel := context.WithTimeout(ctx, o.timeout)
	defer cancel()
	var schemas [2]catalog.Schema
	for i, c := range profiles {
		side := []string{"from", "to"}[i]
		schemas[i], err = readProfileSchema(ctx, c)
		if ctx.Err() != nil {
			return fail(1, ctx.Err())
		}
		if err != nil {
			return fail(1, fmt.Errorf("--%s: %w", side, err))
		}
	}
	d, err := catalog.CompareSchemas(ctx, schemas[0], schemas[1])
	if err != nil {
		return fail(1, err)
	}
	p.audit.Result(len(d.Changes), false)
	if p.machine {
		return output(p.out, p.err, d)
	}
	if err := p.printSchemaDiff(d); err != nil {
		return fail(1, err)
	}
	return 0
}

// Close each pool before opening the other one. Keep configuration, SSH and
// driver errors private, as these can include credentials or server text.
func readProfileSchema(ctx context.Context, c config.Connection) (catalog.Schema, error) {
	if err := ctx.Err(); err != nil {
		return catalog.Schema{}, err
	}
	dsn, err := c.ResolveDSNContext(ctx)
	if err != nil || dsn == "" {
		return catalog.Schema{}, errors.New("cannot resolve saved connection")
	}
	b, err := db.OpenWithSSH(ctx, dsn, true, c.SSH)
	if err != nil {
		return catalog.Schema{}, errors.New("cannot open saved connection")
	}
	defer b.Close()
	if c.SSH != nil {
		stop := context.AfterFunc(ctx, b.Close)
		defer stop()
	}
	s, err := catalog.ReadSchema(ctx, b, c.Name)
	if err != nil {
		return catalog.Schema{}, errors.New("cannot read schema catalog")
	}
	return s, nil
}

func (p printer) printSchemaDiff(d catalog.SchemaDiff) error {
	w := bufio.NewWriter(p.out)
	for i, s := range []catalog.Schema{d.From, d.To} {
		fmt.Fprintf(w, "%s %q · %s · schema %q · %d objects\n", []string{"From", "To"}[i], s.Connection, s.Driver, s.Schema, s.Objects)
		for _, issue := range s.Issues {
			fmt.Fprintf(w, "  %s · %s", issue.Status, issue.Kind)
			if issue.Object != "" {
				fmt.Fprintf(w, " %q", issue.Object)
			}
			fmt.Fprintln(w, " ·", issue.Message)
		}
	}
	if d.DifferentDialects {
		fmt.Fprintln(w, "Different dialects · Only shared fields are compared. Types and names can have different meanings.")
	}
	if d.Partial {
		fmt.Fprintln(w, "Partial comparison · See catalog issues above.")
	}
	for _, c := range d.Changes {
		fmt.Fprintf(w, "%-10s %s %q", strings.ReplaceAll(c.Change, "_", " "), c.Kind, c.Object)
		if c.Name != "" {
			fmt.Fprintf(w, ".%q", c.Name)
		}
		fmt.Fprintln(w)
		fields := c.Fields
		if c.Before == nil {
			fields = slices.Sorted(maps.Keys(c.After))
		}
		if c.After == nil {
			fields = slices.Sorted(maps.Keys(c.Before))
		}
		for _, field := range fields {
			a, b := c.Before[field], c.After[field]
			before, after := property(a), property(b)
			switch {
			case c.Before == nil:
				if b != nil {
					fmt.Fprintf(w, "  %s = %s\n", field, after)
				}
			case c.After == nil:
				if a != nil {
					fmt.Fprintf(w, "  %s = %s\n", field, before)
				}
			case before == after:
				fmt.Fprintf(w, "  %s changed\n", field)
			default:
				fmt.Fprintf(w, "  %s  %s → %s\n", field, before, after)
			}
		}
	}
	fmt.Fprintf(w, "%d visible differences\n", len(d.Changes))
	return w.Flush()
}

func property(value any) string {
	v, _ := json.Marshal(value)
	return render.Cell(string(v))
}
