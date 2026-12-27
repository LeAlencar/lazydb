package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/lealencar/lazydb/internal/update"
	"github.com/spf13/pflag"
)

var errUpdateUsage = errors.New("use lazydb update [--apply] with optional --json or --format table|json")
var runUpdate = update.Run

func (o options) update(ctx context.Context, f *pflag.FlagSet, duplicate, version string, p printer) int {
	invalid := duplicate != "" || f.NArg() != 1
	f.Visit(func(flag *pflag.Flag) {
		switch flag.Name {
		case "apply", "json", "format":
		default:
			invalid = true
		}
	})
	if invalid || f.Changed("apply") && !o.apply ||
		f.Changed("format") && o.format != "json" && (o.format != "table" || o.json) {
		return report(p.err, p.machine, 2, errUpdateUsage)
	}
	result, err := runUpdate(ctx, version, o.apply)
	if err != nil {
		return report(p.err, p.machine, 1, err)
	}
	if p.machine {
		err = json.NewEncoder(p.out).Encode(result)
	} else {
		switch result.Status {
		case "current":
			_, err = fmt.Fprintf(p.out, "lazydb %s is up to date.\n", result.Current)
		case "available":
			_, err = fmt.Fprintf(p.out, "lazydb %s is available (installed %s).\n%s\n", result.Latest, result.Current, result.NextStep)
		case "updated":
			_, err = fmt.Fprintf(p.out, "Updated lazydb from %s to %s.\n", result.Current, result.Latest)
		}
	}
	if err != nil {
		if result.Status == "updated" {
			err = errors.New("lazydb was updated but could not write the receipt to stdout")
		}
		return report(p.err, p.machine, 1, err)
	}
	return 0
}
