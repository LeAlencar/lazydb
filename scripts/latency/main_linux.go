// Command latency measures an uninstrumented lazydb binary on a private Linux PTY.
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
)

const (
	rounds = 20
	moves  = 12
	// Change the fixture ID whenever the workload or timing boundaries change.
	fixture = "v1: warm after one pair, --help --json, --demo 80x24 xterm-256color, reduced motion, mouse off, 6 down + 6 up, GOMAXPROCS=2 GOGC=100"
)

type capture struct {
	Revision string   `json:"revision"`
	Version  string   `json:"version"`
	Host     host     `json:"host"`
	Fixture  string   `json:"fixture"`
	Rounds   int      `json:"rounds"`
	Moves    int      `json:"keys_per_demo"`
	Samples  []sample `json:"samples"`
}

type host struct {
	Kernel    string `json:"linux_kernel"`
	Arch      string `json:"arch"`
	CPU       string `json:"cpu"`
	CPUs      int    `json:"logical_cpus"`
	Toolchain string `json:"toolchain"`
	Build     string `json:"build"`
}

type sample struct {
	Discovery    int64   `json:"discovery_ns"`
	Frame        int64   `json:"first_frame_ns"`
	Keys         []int64 `json:"keys_ns"`
	DiscoveryRSS int64   `json:"discovery_peak_kib"`
	DemoRSS      int64   `json:"demo_peak_kib"`
}

func (r capture) validate() error {
	if r.Revision == "" || r.Version == "" {
		return errors.New("missing revision or version")
	}
	h := r.Host
	if h.Kernel == "" || h.Arch == "" || h.CPU == "" || h.CPUs <= 0 || h.Toolchain == "" || h.Build == "" {
		return errors.New("incomplete host or build metadata")
	}
	if r.Fixture != fixture || r.Rounds != rounds || r.Moves != moves {
		return fmt.Errorf("incompatible fixture or sample counts: need %q, %d rounds of %d keys", fixture, rounds, moves)
	}
	if len(r.Samples) != rounds {
		return fmt.Errorf("got %d samples, want %d", len(r.Samples), rounds)
	}
	for i, s := range r.Samples {
		if s.Discovery <= 0 || s.Frame <= 0 || s.DiscoveryRSS <= 0 || s.DemoRSS <= 0 {
			return fmt.Errorf("round %d: missing or nonpositive latency or peak RSS", i+1)
		}
		if len(s.Keys) != moves {
			return fmt.Errorf("round %d: got %d keyboard samples, want %d", i+1, len(s.Keys), moves)
		}
		if slices.Min(s.Keys) <= 0 {
			return fmt.Errorf("round %d: missing or nonpositive keyboard latency", i+1)
		}
	}
	return nil
}

func load(path string) (capture, error) {
	f, err := os.Open(path)
	if err != nil {
		return capture{}, err
	}
	defer f.Close()
	var r capture
	d := json.NewDecoder(f)
	d.DisallowUnknownFields()
	if err := d.Decode(&r); err != nil {
		return capture{}, err
	}
	if d.Decode(new(any)) != io.EOF {
		return capture{}, errors.New("unexpected data after capture")
	}
	return r, r.validate()
}

// Use the midpoint for even medians and the nearest rank for p95.
func summary(values []int64) (median, p95 float64) {
	ordered := slices.Clone(values)
	slices.Sort(ordered)
	n := len(ordered)
	return (float64(ordered[(n-1)/2]) + float64(ordered[n/2])) / 2, float64(ordered[(95*n-1)/100])
}

type metric struct {
	name, unit string
	values     []int64
}

func (r capture) metrics() []metric {
	var discovery, frame, keys, cliRSS, demoRSS []int64
	for _, s := range r.Samples {
		discovery = append(discovery, s.Discovery)
		frame = append(frame, s.Frame)
		keys = append(keys, s.Keys...)
		cliRSS = append(cliRSS, s.DiscoveryRSS)
		demoRSS = append(demoRSS, s.DemoRSS)
	}
	return []metric{
		{"CLI discovery", "ms", discovery},
		{"First demo frame", "ms", frame},
		{"Arrow to selection", "ms", keys},
		{"CLI peak RSS", "KiB", cliRSS},
		{"Demo peak RSS", "KiB", demoRSS},
	}
}

func compare(w io.Writer, base, next capture) error {
	if base.Host != next.Host {
		return fmt.Errorf("host or build mismatch: %+v vs %+v", base.Host, next.Host)
	}
	fmt.Fprintf(w, "lazydb %s (%s) -> %s (%s)\n", base.Version, base.Revision, next.Version, next.Revision)
	fmt.Fprintf(w, "%-20s %4s %-6s %-4s %12s %12s %12s %9s\n", "Metric", "N", "Stat", "Unit", "Baseline", "Candidate", "Delta", "Change")
	candidate := next.metrics()
	for i, m := range base.metrics() {
		a, p := summary(m.values)
		b, q := summary(candidate[i].values)
		row := func(stat string, from, to float64) {
			if m.unit == "ms" {
				from, to = from/1e6, to/1e6
			}
			fmt.Fprintf(w, "%-20s %4d %-6s %-4s %12.3f %12.3f %+12.3f %+8.2f%%\n",
				m.name, len(m.values), stat, m.unit, from, to, to-from, 100*(to-from)/from)
		}
		row("median", a, b)
		row("p95", p, q)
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
		base, err := load(args[1])
		if err != nil {
			return fmt.Errorf("baseline: %w", err)
		}
		next, err := load(args[2])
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
