package main

import (
	"io"
	"math"
	"strings"
	"testing"
)

// Use fixed Go output and CSV measurements. No benchmarks run in these tests.
func capture(withStream bool) string {
	header := `commit: baseline
toolchain: go1.26.0
settings: GOFLAGS=-p=2 GOMAXPROCS=2 GOGC=100 GOMEMLIMIT=off count=3
goos: linux
goarch: amd64
cpu: test processor
`
	bench := `BenchmarkFind10000Tables-2      100  100 ns/op  200 B/op  10 allocs/op
BenchmarkCatalog10000/Filter-2  100  100 ns/op  200 B/op  10 allocs/op
BenchmarkCatalog10000/FilterAndRender-2 100 100 ns/op 200 B/op 10 allocs/op
BenchmarkGrid500/Move-2 998 12.5 ns/op 0 B/op 0 allocs/op
BenchmarkGrid500/MoveAndRender-2 998 100 ns/op 200 B/op 10 allocs/op
PASS
`
	if !withStream {
		return header + "stream: no\n" + strings.Repeat(bench, 3) + "benchmarks complete\n"
	}
	csv := `=== RUN   TestStreamCSVScale/10000
    scale_test.go:30: rows=10000 batches=40 max_batch=256 elapsed=8.25ms rows/s=1212121 heap_start_B=500 heap_peak_B=800 total_alloc_B=1000
    scale_test.go:30: rows=1000000 batches=3907 max_batch=256 elapsed=800ms rows/s=1250000 heap_start_B=500 heap_peak_B=1000 total_alloc_B=20000
PASS
`
	return header + "stream: yes\n" + strings.Repeat(bench, 3) + strings.Repeat(csv, 3) + "benchmarks complete\n"
}

func parsed(t *testing.T, text string) run {
	t.Helper()
	r, err := readRun(strings.NewReader(text))
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestMedianAndTolerances(t *testing.T) {
	input := capture(false)
	next := strings.Replace(input, "baseline", "candidate", 1)
	for _, replacement := range []string{
		"5000 ns/op  210 B/op  10 allocs/op",
		"105 ns/op  900 B/op  10 allocs/op",
		"115 ns/op  200 B/op  1 allocs/op",
	} {
		const prefix = "BenchmarkFind10000Tables-2      100  "
		next = strings.Replace(next, prefix+"100 ns/op  200 B/op  10 allocs/op", prefix+replacement, 1)
	}
	var out strings.Builder
	base, candidate := parsed(t, input), parsed(t, next)
	if err := compare(&out, base, candidate, tolerances{15, 5, 25}); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	report := strings.Join(strings.Fields(out.String()), " ")
	for _, want := range []string{
		"baseline -> candidate",
		"Find10000Tables ns/op 100 115 +15.00% 15% noise",
		"Find10000Tables B/op 200 210 +5.00% 5% noise",
		"Find10000Tables allocs/op 10 10 +0.00% 5% noise",
		"Grid500/Move B/op 0 0 +0.00% 5% noise",
	} {
		if !strings.Contains(report, want) {
			t.Errorf("missing %q in %s", want, report)
		}
	}
	if strings.Contains(report, "StreamCSV") {
		t.Fatal("compared unrequested streaming cases")
	}
	if err := compare(io.Discard, base, candidate, tolerances{14, 4, 25}); err == nil {
		t.Fatal("stricter tolerances should flag the same measurements")
	}
}

func TestRegressionsAndImprovements(t *testing.T) {
	input := capture(true)
	next := strings.NewReplacer(
		"12.5 ns/op 0 B/op 0 allocs/op", "10 ns/op 8 B/op 1 allocs/op",
		"elapsed=800ms", "elapsed=1.2s",
		"heap_peak_B=800", "heap_peak_B=1000",
		"heap_peak_B=1000", "heap_peak_B=1300",
		"total_alloc_B=20000", "total_alloc_B=18000",
	).Replace(input)
	var out strings.Builder
	err := compare(&out, parsed(t, input), parsed(t, next), tolerances{15, 5, 25})
	if err == nil || !strings.Contains(err.Error(), "4 metric") {
		t.Fatalf("expected four regressions, got %v\n%s", err, out.String())
	}
	report := strings.Join(strings.Fields(out.String()), " ")
	for _, want := range []string{
		"Grid500/Move ns/op 12.5 10 -20.00% 15% improvement",
		"Grid500/Move B/op 0 8 new 5% regression",
		"Grid500/Move allocs/op 0 1 new 5% regression",
		"StreamCSV/10000 heap_peak_B 800 1000 +25.00% 25% noise",
		"StreamCSV/1000000 elapsed_ms 800 1200 +50.00% 15% regression",
		"StreamCSV/1000000 total_alloc_B 20000 18000 -10.00% 5% improvement",
		"StreamCSV/1000000 heap_peak_B 1000 1300 +30.00% 25% regression",
	} {
		if !strings.Contains(report, want) {
			t.Errorf("missing %q in %s", want, report)
		}
	}
}

func TestRejectInvalidCaptures(t *testing.T) {
	input := capture(true)
	for _, test := range []struct{ before, after, want string }{
		{"benchmarks complete", "", "incomplete"},
		{"benchmarks complete", "BenchmarkGrid500/Move-2 998 50 ns/op 0 B/op 0 allocs/op\nbenchmarks complete", "extra sample"},
		{"BenchmarkFind", "removed", "Find10000Tables: missing"},
		{"scale_test.go:30: rows=1000000", "removed", "StreamCSV/1000000: missing"},
		{"998", "997", "iterations"},
		{"100 ns/op", "NaN ns/op", "invalid benchmark"},
		{"allocs/op", "", "invalid benchmark"},
		{"elapsed=800ms", "elapsed=bogus", "invalid streaming"},
		{"total_alloc_B=20000", "", "invalid streaming"},
		{"stream: yes", "stream: no", "unexpected streaming"},
		{"cpu: test processor", "cpu: test processor\ncpu: different", "inconsistent cpu"},
	} {
		text := strings.ReplaceAll(input, test.before, test.after)
		if _, err := readRun(strings.NewReader(text)); err == nil || !strings.Contains(err.Error(), test.want) {
			t.Errorf("replaced %q: got %v, want %q", test.before, err, test.want)
		}
	}
}

func TestIncompatibleRunsAndInvalidLimits(t *testing.T) {
	base := parsed(t, capture(true))
	if err := compare(io.Discard, base, parsed(t, capture(false)), tolerances{}); err == nil || !strings.Contains(err.Error(), "--stream") {
		t.Fatalf("expected missing streaming warning, got %v", err)
	}
	for _, key := range []string{"cpu", "goos", "goarch", "toolchain", "settings"} {
		next := parsed(t, capture(true))
		next.info[key] = "other"
		if err := compare(io.Discard, base, next, tolerances{}); err == nil || !strings.Contains(err.Error(), key) {
			t.Errorf("expected %s mismatch, got %v", key, err)
		}
	}
	for _, limits := range []tolerances{{time: -1}, {alloc: math.NaN()}, {heap: math.Inf(1)}} {
		if err := compare(io.Discard, base, base, limits); err == nil {
			t.Errorf("accepted invalid tolerances %v", limits)
		}
	}
}
