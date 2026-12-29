// Package latency reads and compares Linux PTY captures without launching a process.
package latency

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
)

const (
	Rounds = 20
	Moves  = 12
	// Change the fixture ID whenever the workload or timing boundaries change.
	Fixture = "v1: warm after one pair, --help --json, --demo 80x24 xterm-256color, reduced motion, mouse off, 6 down + 6 up, GOMAXPROCS=2 GOGC=100"
)

type Capture struct {
	Revision string   `json:"revision"`
	Version  string   `json:"version"`
	Host     Host     `json:"host"`
	Fixture  string   `json:"fixture"`
	Rounds   int      `json:"rounds"`
	Moves    int      `json:"keys_per_demo"`
	Samples  []Sample `json:"samples"`
}

type Host struct {
	Kernel    string `json:"linux_kernel"`
	Arch      string `json:"arch"`
	CPU       string `json:"cpu"`
	CPUs      int    `json:"logical_cpus"`
	Toolchain string `json:"toolchain"`
	Build     string `json:"build"`
}

type Sample struct {
	Discovery    int64   `json:"discovery_ns"`
	Frame        int64   `json:"first_frame_ns"`
	Keys         []int64 `json:"keys_ns"`
	DiscoveryRSS int64   `json:"discovery_peak_kib"`
	DemoRSS      int64   `json:"demo_peak_kib"`
}

func (r Capture) Validate() error {
	if r.Revision == "" || r.Version == "" {
		return errors.New("missing revision or version")
	}
	h := r.Host
	if h.Kernel == "" || h.Arch == "" || h.CPU == "" || h.CPUs <= 0 || h.Toolchain == "" || h.Build == "" {
		return errors.New("incomplete host or build metadata")
	}
	if r.Fixture != Fixture || r.Rounds != Rounds || r.Moves != Moves {
		return fmt.Errorf("incompatible fixture or sample counts: need %q, %d rounds of %d keys", Fixture, Rounds, Moves)
	}
	if len(r.Samples) != Rounds {
		return fmt.Errorf("got %d samples, want %d", len(r.Samples), Rounds)
	}
	for i, s := range r.Samples {
		if s.Discovery <= 0 || s.Frame <= 0 || s.DiscoveryRSS <= 0 || s.DemoRSS <= 0 {
			return fmt.Errorf("round %d: missing or nonpositive latency or peak RSS", i+1)
		}
		if len(s.Keys) != Moves {
			return fmt.Errorf("round %d: got %d keyboard samples, want %d", i+1, len(s.Keys), Moves)
		}
		if slices.Min(s.Keys) <= 0 {
			return fmt.Errorf("round %d: missing or nonpositive keyboard latency", i+1)
		}
	}
	return nil
}

func Load(path string) (Capture, error) {
	f, err := os.Open(path)
	if err != nil {
		return Capture{}, err
	}
	defer f.Close()
	var r Capture
	d := json.NewDecoder(f)
	d.DisallowUnknownFields()
	if err := d.Decode(&r); err != nil {
		return Capture{}, err
	}
	if d.Decode(new(any)) != io.EOF {
		return Capture{}, errors.New("unexpected data after capture")
	}
	return r, r.Validate()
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

func (r Capture) metrics() []metric {
	var discovery, frame, keys, cliRSS, demoRSS []int64
	for _, s := range r.Samples {
		discovery = append(discovery, s.Discovery)
		frame = append(frame, s.Frame)
		keys = append(keys, s.Keys...)
		cliRSS = append(cliRSS, s.DiscoveryRSS)
		demoRSS = append(demoRSS, s.DemoRSS)
	}
	return []metric{
		{"CLI discovery", "ns", discovery},
		{"First demo frame", "ns", frame},
		{"Arrow to selection", "ns", keys},
		{"CLI peak RSS", "KiB", cliRSS},
		{"Demo peak RSS", "KiB", demoRSS},
	}
}

// Measurement keeps timings in nanoseconds so callers can apply percentage
// limits before rounding or converting for display.
type Measurement struct {
	Name, Unit, Stat    string
	Samples             int
	Baseline, Candidate float64
}

// Compare requires matching hosts and builds. Load validates each workload.
func Compare(base, next Capture) ([]Measurement, error) {
	if base.Host != next.Host {
		return nil, fmt.Errorf("host or build mismatch: %+v vs %+v", base.Host, next.Host)
	}
	var rows []Measurement
	candidate := next.metrics()
	for i, m := range base.metrics() {
		a, p := summary(m.values)
		b, q := summary(candidate[i].values)
		rows = append(rows,
			Measurement{m.name, m.unit, "median", len(m.values), a, b},
			Measurement{m.name, m.unit, "p95", len(m.values), p, q},
		)
	}
	return rows, nil
}
