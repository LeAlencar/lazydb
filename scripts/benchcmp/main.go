// Command benchcmp compares local benchmark logs or release capture directories.
package main

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"slices"
	"strings"
	"time"
)

var benchmarks = []string{
	"Find10000Tables",
	"Catalog10000/Filter", "Catalog10000/FilterAndRender",
	"Grid500/Move", "Grid500/MoveAndRender",
}

var exports = []string{"StreamCSV/10000", "StreamCSV/1000000"}

// Go reports ns/op, B/op and allocs/op. CSV reports elapsed ms, total
// allocated bytes and sampled peak heap bytes for the entire export.
type sample [3]float64

type run struct {
	info    map[string]string
	samples map[string][]sample
}

func (r run) cases() []string {
	if r.info["stream"] == "yes" {
		return slices.Concat(benchmarks, exports)
	}
	return benchmarks
}

func benchmark(line string) (string, sample, error) {
	var name string
	var n, bytes, allocs int
	var ns float64
	_, err := fmt.Sscanf(line, "Benchmark%s %d %f ns/op %d B/op %d allocs/op", &name, &n, &ns, &bytes, &allocs)
	name, ok := strings.CutSuffix(name, "-2")
	if err != nil || !ok || !slices.Contains(benchmarks, name) ||
		ns <= 0 || math.IsNaN(ns) || math.IsInf(ns, 0) || bytes < 0 || allocs < 0 {
		return "", sample{}, errors.New("invalid benchmark or missing -benchmem metrics")
	}
	want := 100
	if strings.HasPrefix(name, "Grid500/") {
		want = 998
	}
	if n != want {
		return "", sample{}, fmt.Errorf("%s: got %d iterations, want %d", name, n, want)
	}
	return name, sample{ns, float64(bytes), float64(allocs)}, nil
}

func stream(line string) (string, sample, error) {
	var rows, batches, largest, rate, start, peak, total int
	var elapsed string
	_, err := fmt.Sscanf(line, "rows=%d batches=%d max_batch=%d elapsed=%s rows/s=%d heap_start_B=%d heap_peak_B=%d total_alloc_B=%d",
		&rows, &batches, &largest, &elapsed, &rate, &start, &peak, &total)
	d, parseErr := time.ParseDuration(elapsed)
	name := fmt.Sprintf("StreamCSV/%d", rows)
	if err != nil || parseErr != nil || d <= 0 || !slices.Contains(exports, name) ||
		batches <= 0 || largest <= 0 || largest > 256 || rate <= 0 || start < 0 || peak < start || total < 0 {
		return "", sample{}, errors.New("invalid streaming measurement")
	}
	return name, sample{float64(d) / float64(time.Millisecond), float64(total), float64(peak)}, nil
}

func readRun(in io.Reader) (run, error) {
	r := run{make(map[string]string), make(map[string][]sample)}
	scanner := bufio.NewScanner(in)
	last := ""
	for lineNo := 1; scanner.Scan(); lineNo++ {
		last = strings.TrimSpace(scanner.Text())
		key, value, _ := strings.Cut(last, ": ")
		var name string
		var s sample
		var err error
		switch {
		case strings.HasPrefix(last, "Benchmark"):
			name, s, err = benchmark(last)
		case strings.HasPrefix(value, "rows="):
			name, s, err = stream(value)
		default:
			switch key {
			case "commit", "toolchain", "settings", "stream", "goos", "goarch", "cpu":
				if prev, ok := r.info[key]; ok && prev != value {
					return run{}, fmt.Errorf("line %d: inconsistent %s", lineNo, key)
				}
				r.info[key] = value
			}
			continue
		}
		if err != nil {
			return run{}, fmt.Errorf("line %d: %w", lineNo, err)
		}
		if len(r.samples[name]) == 3 {
			return run{}, fmt.Errorf("%s: extra sample on line %d", name, lineNo)
		}
		r.samples[name] = append(r.samples[name], s)
	}
	if err := scanner.Err(); err != nil {
		return run{}, err
	}
	if last != "benchmarks complete" {
		return run{}, errors.New("incomplete capture: rerun scripts/bench.sh")
	}
	for _, key := range []string{"commit", "toolchain", "settings", "goos", "goarch"} {
		if r.info[key] == "" {
			return run{}, fmt.Errorf("missing %s", key)
		}
	}
	if r.info["stream"] != "yes" && r.info["stream"] != "no" {
		return run{}, errors.New("missing or invalid stream setting")
	}
	cases := r.cases()
	for _, name := range cases {
		if n := len(r.samples[name]); n < 3 {
			return run{}, fmt.Errorf("%s: missing samples (got %d, want 3)", name, n)
		}
	}
	if len(r.samples) != len(cases) {
		return run{}, errors.New("unexpected streaming samples without --stream")
	}
	return r, nil
}

func load(path string) (run, error) {
	f, err := os.Open(path)
	if err != nil {
		return run{}, err
	}
	defer f.Close()
	return readRun(f)
}

func median(samples []sample, metric int) float64 {
	values := []float64{samples[0][metric], samples[1][metric], samples[2][metric]}
	slices.Sort(values)
	return values[1]
}

type tolerances struct {
	time, alloc, heap float64
}

func validateTolerances(limits ...float64) error {
	for _, v := range limits {
		if v < 0 || math.IsNaN(v) || math.IsInf(v, 0) {
			return errors.New("tolerances must be finite, nonnegative percentages")
		}
	}
	return nil
}

func benchmarkMetrics(base, next run, t tolerances) ([]metric, error) {
	if err := validateTolerances(t.time, t.alloc, t.heap); err != nil {
		return nil, err
	}
	if base.info["stream"] != next.info["stream"] {
		return nil, errors.New("missing streaming benchmarks: use the same --stream setting for both runs")
	}
	for _, key := range []string{"toolchain", "settings", "goos", "goarch", "cpu"} {
		if base.info[key] != next.info[key] {
			return nil, fmt.Errorf("%s mismatch (%q vs %q): collect a matching baseline", key, base.info[key], next.info[key])
		}
	}
	var rows []metric
	for _, name := range base.cases() {
		units := [3]string{"ns/op", "B/op", "allocs/op"}
		limits := [3]float64{t.time, t.alloc, t.alloc}
		if slices.Contains(exports, name) {
			units = [3]string{"elapsed_ms", "total_alloc_B", "heap_peak_B"}
			limits[2] = t.heap
		}
		for i, unit := range units {
			a, b := median(base.samples[name], i), median(next.samples[name], i)
			m := measure(name, "median", unit, 3, a, b, limits[i])
			if m.Change != nil && math.IsInf(*m.Change, 0) {
				return nil, fmt.Errorf("%s %s: percentage change out of range", name, unit)
			}
			rows = append(rows, m)
		}
	}
	return rows, nil
}

func compare(out io.Writer, base, next run, t tolerances) error {
	rows, err := benchmarkMetrics(base, next, t)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "Medians of 3   %s -> %s\n", base.info["commit"], next.info["commit"])
	fmt.Fprintf(out, "%-29s %-14s %12s %12s %9s %8s  %s\n", "Case", "Metric", "Baseline", "Candidate", "Change", "Limit", "Result")
	regressions := 0
	for _, m := range rows {
		if m.Result == "regression" {
			regressions++
		}
		fmt.Fprintf(out, "%-29s %-14s %12.12g %12.12g %9s %7g%%  %s\n", m.Case, m.Unit, m.Baseline, m.Candidate, m.changeText(), m.Tolerance, m.Result)
	}
	if regressions == 1 {
		return errors.New("1 metric exceeded tolerance")
	}
	if regressions > 1 {
		return fmt.Errorf("%d metrics exceeded tolerance", regressions)
	}
	return nil
}

func (t *tolerances) flags(f *flag.FlagSet) {
	f.Float64Var(&t.time, "time", 15, "tolerance for time (%)")
	f.Float64Var(&t.alloc, "alloc", 5, "tolerance for allocated bytes and allocation counts (%)")
	f.Float64Var(&t.heap, "heap", 25, "tolerance for sampled peak heap (%)")
}

func main() {
	if len(os.Args) > 1 && os.Args[1] == "release" {
		os.Exit(release(os.Args[2:], os.Stdout, os.Stderr))
	}
	var t tolerances
	t.flags(flag.CommandLine)
	flag.Usage = func() {
		fmt.Fprintln(os.Stderr, "usage: benchcmp [flags] BASELINE CANDIDATE")
		fmt.Fprintln(os.Stderr, "       benchcmp release [flags] BASELINE_DIR CANDIDATE_DIR (see release -h)")
		flag.PrintDefaults()
	}
	flag.Parse()
	if flag.NArg() != 2 {
		flag.Usage()
		os.Exit(2)
	}
	base, err := load(flag.Arg(0))
	if err != nil {
		fmt.Fprintln(os.Stderr, "baseline:", err)
		os.Exit(1)
	}
	next, err := load(flag.Arg(1))
	if err != nil {
		fmt.Fprintln(os.Stderr, "candidate:", err)
		os.Exit(1)
	}
	if err := compare(os.Stdout, base, next, t); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
