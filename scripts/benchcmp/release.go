package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"path/filepath"
	"strings"

	"github.com/lealencar/lazydb/scripts/internal/latency"
)

type releaseInfo struct {
	Revision string       `json:"revision"`
	Version  string       `json:"version"`
	Host     latency.Host `json:"host"`
	Settings string       `json:"benchmark_settings"`
	CPU      string       `json:"benchmark_cpu"`
	Stream   bool         `json:"stream"`
}

type releaseReport struct {
	SchemaVersion int          `json:"schema_version"`
	Status        string       `json:"status"`
	Compatible    bool         `json:"compatible"`
	Baseline      *releaseInfo `json:"baseline"`
	Candidate     *releaseInfo `json:"candidate"`
	Regressions   int          `json:"regressions"`
	Metrics       []metric     `json:"metrics"`
	Error         string       `json:"error,omitempty"`
}

type releaseCapture struct {
	timings latency.Capture
	bench   run
}

func (c releaseCapture) info() *releaseInfo {
	b := c.bench.info
	return &releaseInfo{
		Revision: c.timings.Revision, Version: c.timings.Version, Host: c.timings.Host,
		Settings: b["settings"], CPU: b["cpu"], Stream: b["stream"] == "yes",
	}
}

// A valid log and a valid latency capture can still describe different builds.
func loadRelease(dir string) (releaseCapture, error) {
	t, err := latency.Load(filepath.Join(dir, "latency.json"))
	if err != nil {
		return releaseCapture{}, fmt.Errorf("latency.json: %w", err)
	}
	b, err := load(filepath.Join(dir, "bench.txt"))
	if err != nil {
		return releaseCapture{}, fmt.Errorf("bench.txt: %w", err)
	}
	for _, field := range []struct{ key, want string }{
		{"commit", t.Revision}, {"toolchain", t.Host.Toolchain},
		{"goos", "linux"}, {"goarch", t.Host.Arch}, {"cpu", t.Host.CPU},
	} {
		value := b.info[field.key]
		if field.key == "cpu" && value == "" {
			continue // Go omits this header on some platforms.
		}
		if value != field.want {
			return releaseCapture{}, fmt.Errorf("%s mismatch between bench.txt (%q) and latency.json (%q)", field.key, value, field.want)
		}
	}
	return releaseCapture{t, b}, nil
}

func (r *releaseReport) compare(baseDir, nextDir string, t tolerances, rss float64) error {
	if err := validateTolerances(t.time, t.alloc, t.heap, rss); err != nil {
		return err
	}
	base, err := loadRelease(baseDir)
	if err != nil {
		return fmt.Errorf("baseline: %w", err)
	}
	r.Baseline = base.info()
	next, err := loadRelease(nextDir)
	if err != nil {
		return fmt.Errorf("candidate: %w", err)
	}
	r.Candidate = next.info()
	timings, err := latency.Compare(base.timings, next.timings)
	if err != nil {
		return err
	}
	benchmarks, err := benchmarkMetrics(base.bench, next.bench, t)
	if err != nil {
		return err
	}

	// Never publish a partial verdict if either comparison was unusable.
	r.Compatible = true
	r.Status = "pass"
	for _, m := range timings {
		limit := t.time
		if m.Unit == "KiB" {
			limit = rss
		}
		r.Metrics = append(r.Metrics, measure(m.Name, m.Stat, m.Unit, m.Samples, m.Baseline, m.Candidate, limit))
	}
	r.Metrics = append(r.Metrics, benchmarks...)
	for _, m := range r.Metrics {
		if m.Result == "regression" {
			r.Status = "regression"
			r.Regressions++
		}
	}
	return nil
}

func (r releaseReport) summary(out io.Writer, t tolerances, rss float64) error {
	var text strings.Builder
	h := r.Baseline.Host
	fmt.Fprintf(&text, "%s -> %s\n", r.Baseline.Revision, r.Candidate.Revision)
	fmt.Fprintf(&text, "Matched Linux %s/%s, %s (%d CPUs), %s, stream=%t\n", h.Kernel, h.Arch, h.CPU, h.CPUs, h.Toolchain, r.Baseline.Stream)
	fmt.Fprintf(&text, "Limits  time %g%%  RSS %g%%  allocations %g%%  heap %g%%\n", t.time, rss, t.alloc, t.heap)
	for _, m := range r.Metrics {
		if m.Result == "noise" {
			continue
		}
		if m.Unit == "ns" {
			m.Baseline, m.Candidate, m.Delta, m.Unit = m.Baseline/1e6, m.Candidate/1e6, m.Delta/1e6, "ms"
		}
		fmt.Fprintf(&text, "%s  %s %s  %g -> %g %s (%+g, %s, limit %g%%)\n",
			m.Result, m.Case, m.Stat, m.Baseline, m.Candidate, m.Unit, m.Delta, m.changeText(), m.Tolerance)
	}
	fmt.Fprintf(&text, "%s  %d of %d metrics exceeded tolerance\n", strings.ToUpper(r.Status), r.Regressions, len(r.Metrics))
	_, err := io.WriteString(out, text.String())
	return err
}

func release(args []string, out, stderr io.Writer) int {
	f := flag.NewFlagSet("benchcmp release", flag.ContinueOnError)
	f.SetOutput(stderr)
	var t tolerances
	t.flags(f)
	rss := f.Float64("rss", 10, "tolerance for CLI and demo peak RSS (%)")
	asJSON := f.Bool("json", false, "write the complete comparison as JSON")
	f.Usage = func() {
		fmt.Fprintln(stderr, "usage: benchcmp release [flags] BASELINE_DIR CANDIDATE_DIR")
		fmt.Fprintln(stderr, "Each directory must contain latency.json and bench.txt. Exit 0 on pass, 1 on regression, 2 on error.")
		f.PrintDefaults()
	}
	if err := f.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if f.NArg() != 2 {
		f.Usage()
		return 2
	}
	r := releaseReport{SchemaVersion: 1, Metrics: []metric{}}
	code := 0
	if err := r.compare(f.Arg(0), f.Arg(1), t, *rss); err != nil {
		r.Status, r.Error, code = "invalid", err.Error(), 2
	} else if r.Regressions > 0 {
		code = 1
	}
	var err error
	switch {
	case *asJSON:
		err = json.NewEncoder(out).Encode(r)
	case r.Error != "":
		fmt.Fprintln(stderr, "invalid comparison:", r.Error)
	default:
		err = r.summary(out, t, *rss)
	}
	if err != nil {
		fmt.Fprintln(stderr, "write comparison:", err)
		return 2
	}
	return code
}
