// Command latency measures an uninstrumented lazydb binary on a private Linux PTY.
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/lealencar/lazydb/scripts/internal/latency"
)

func compare(w io.Writer, base, next latency.Capture) error {
	rows, err := latency.Compare(base, next)
	if err != nil {
		return err
	}
	fmt.Fprintf(w, "lazydb %s (%s) -> %s (%s)\n", base.Version, base.Revision, next.Version, next.Revision)
	fmt.Fprintf(w, "%-20s %4s %-6s %-4s %12s %12s %12s %9s\n", "Metric", "N", "Stat", "Unit", "Baseline", "Candidate", "Delta", "Change")
	for _, m := range rows {
		from, to, unit := m.Baseline, m.Candidate, m.Unit
		if unit == "ns" {
			from, to, unit = from/1e6, to/1e6, "ms"
		}
		fmt.Fprintf(w, "%-20s %4d %-6s %-4s %12.3f %12.3f %+12.3f %+8.2f%%\n",
			m.Name, m.Samples, m.Stat, unit, from, to, to-from, 100*(to-from)/from)
	}
	return nil
}

func run(args []string, out io.Writer) error {
	switch {
	case len(args) == 2 && args[0] == "collect":
		r, err := collect(args[1])
		if err != nil {
			return err
		}
		return json.NewEncoder(out).Encode(r)
	case len(args) == 3 && args[0] == "compare":
		base, err := latency.Load(args[1])
		if err != nil {
			return fmt.Errorf("baseline: %w", err)
		}
		next, err := latency.Load(args[2])
		if err != nil {
			return fmt.Errorf("candidate: %w", err)
		}
		return compare(out, base, next)
	default:
		return errors.New("usage: latency collect LAZYDB | latency compare BASELINE.json CANDIDATE.json")
	}
}

func main() {
	if err := run(os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
