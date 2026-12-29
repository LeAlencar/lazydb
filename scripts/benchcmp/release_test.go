package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	releaseBase = "testdata/baseline"
	releaseNext = "testdata/candidate"
)

func runRelease(t *testing.T, code int, args ...string) (string, string) {
	t.Helper()
	var out, stderr strings.Builder
	if got := release(args, &out, &stderr); got != code {
		t.Fatalf("%v: got exit %d, want %d\n%s%s", args, got, code, out.String(), stderr.String())
	}
	return out.String(), stderr.String()
}

func releaseJSON(t *testing.T, code int, args ...string) releaseReport {
	t.Helper()
	out, stderr := runRelease(t, code, append([]string{"-json"}, args...)...)
	var r releaseReport
	if err := json.Unmarshal([]byte(out), &r); err != nil || stderr != "" || r.SchemaVersion != 1 || r.Metrics == nil {
		t.Fatalf("invalid JSON report: %v\n%s%s", err, out, stderr)
	}
	return r
}

func TestReleaseRecordedComparison(t *testing.T) {
	out, stderr := runRelease(t, 1, releaseBase, releaseNext)
	for _, want := range []string{
		"Matched Linux 6.12-example/amd64, Synthetic CPU (4 CPUs), go1.26.0, stream=true",
		"Limits  time 15%  RSS 10%  allocations 5%  heap 25%",
		"First demo frame p95  30 -> 36 ms (+6, +20.00%, limit 15%)",
		"Demo peak RSS p95", "Find10000Tables median", "StreamCSV/1000000 median",
		"REGRESSION  4 of 31 metrics exceeded tolerance",
	} {
		if !strings.Contains(out, want) || stderr != "" {
			t.Errorf("missing %q or unexpected stderr in %s%s", want, out, stderr)
		}
	}
	r := releaseJSON(t, 1, releaseBase, releaseNext)
	if !r.Compatible || r.Status != "regression" || r.Regressions != 4 || len(r.Metrics) != 31 || r.Error != "" {
		t.Fatalf("unexpected verdict: %+v", r)
	}
	if r.Baseline.Revision != strings.Repeat("a", 40) || r.Candidate.Revision != strings.Repeat("b", 40) ||
		r.Baseline.Host != r.Candidate.Host || r.Baseline.Host.Toolchain != "go1.26.0" || !r.Candidate.Stream {
		t.Fatalf("wrong provenance: %+v -> %+v", r.Baseline, r.Candidate)
	}
	for _, tc := range []struct {
		index               int
		name, stat, unit    string
		n                   int
		a, b, change, limit float64
		result              string
	}{
		{0, "CLI discovery", "median", "ns", 20, 10e6, 11.5e6, 15, 15, "noise"},
		{3, "First demo frame", "p95", "ns", 20, 30e6, 36e6, 20, 15, "regression"},
		{5, "Arrow to selection", "p95", "ns", 240, 16e6, 18.4e6, 15, 15, "noise"},
		{7, "CLI peak RSS", "p95", "KiB", 20, 20000, 22000, 10, 10, "noise"},
		{9, "Demo peak RSS", "p95", "KiB", 20, 40000, 48000, 20, 10, "regression"},
		{10, "Find10000Tables", "median", "ns/op", 3, 100, 116, 16, 15, "regression"},
		{11, "Find10000Tables", "median", "B/op", 3, 200, 210, 5, 5, "noise"},
		{20, "Grid500/Move", "median", "B/op", 3, 0, 0, 0, 5, "noise"},
		{30, "StreamCSV/1000000", "median", "heap_peak_B", 3, 1000, 1300, 30, 25, "regression"},
	} {
		m := r.Metrics[tc.index]
		if m.Case != tc.name || m.Stat != tc.stat || m.Unit != tc.unit || m.Samples != tc.n ||
			m.Baseline != tc.a || m.Candidate != tc.b || m.Delta != tc.b-tc.a ||
			m.Change == nil || *m.Change != tc.change || m.Tolerance != tc.limit || m.Result != tc.result {
			t.Errorf("row %d: got %+v, want %+v", tc.index, m, tc)
		}
	}

	pass := releaseJSON(t, 0, "-time", "20", "-rss", "20", "-heap", "30", releaseBase, releaseNext)
	if !pass.Compatible || pass.Status != "pass" || pass.Regressions != 0 || pass.Metrics[3].Tolerance != 20 {
		t.Fatalf("inclusive thresholds: %+v", pass)
	}
	reverse := releaseJSON(t, 0, releaseNext, releaseBase)
	if reverse.Metrics[3].Result != "improvement" || reverse.Metrics[3].Delta != -6e6 {
		t.Fatalf("wrong direction: %+v", reverse.Metrics[3])
	}
}

func TestReleaseStableJSONAtDecimalBoundary(t *testing.T) {
	first, _ := runRelease(t, 1, "-json", releaseBase, releaseNext)
	second, _ := runRelease(t, 1, "-json", releaseBase, releaseNext)
	if first != second {
		t.Fatal("the same captures produced different reports")
	}
	// Pin the wire format independently of the Go struct tags.
	const want = `{"case":"StreamCSV/10000","stat":"median","unit":"elapsed_ms","samples":3,"baseline":8.2,"candidate":9.43,"delta":1.23,"change_percent":15,"tolerance_percent":15,"result":"noise"}`
	if !strings.HasPrefix(first, `{"schema_version":1,"status":"regression","compatible":true,`) || !strings.Contains(first, want) {
		t.Fatalf("unexpected release JSON: %s", first)
	}
}

// Compose missing and mismatched pairs from the same recorded inputs.
func releasePair(t *testing.T, timings, bench string) string {
	t.Helper()
	dir := t.TempDir()
	for name, content := range map[string]string{"latency.json": timings, "bench.txt": bench} {
		if content != "" {
			if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
	return dir
}

func releaseFixture(t *testing.T, dir, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestReleaseInvalidInputsHaveNoVerdict(t *testing.T) {
	timings := releaseFixture(t, releaseNext, "latency.json")
	bench := releaseFixture(t, releaseNext, "bench.txt")
	for _, tc := range []struct{ name, timings, bench, want string }{
		{"missing latency", "", bench, "candidate: latency.json"},
		{"missing benchmarks", timings, "", "candidate: bench.txt"},
		{"bad sample", strings.Replace(timings, "11500000", "0", 1), bench, "round 1"},
		{"truncated", timings, strings.TrimSuffix(bench, "benchmarks complete\n"), "incomplete capture"},
		{"revision", timings, releaseFixture(t, releaseBase, "bench.txt"), "commit mismatch"},
		{"toolchain", timings, strings.Replace(bench, "go1.26.0", "go1.27.0", 1), "toolchain mismatch"},
		{"arch", timings, strings.Replace(bench, "amd64", "arm64", 1), "goarch mismatch"},
		{"os", timings, strings.Replace(bench, "linux", "darwin", 1), "goos mismatch"},
		{"CPU", timings, strings.Replace(bench, "Synthetic CPU", "Other CPU", 1), "cpu mismatch"},
		{"host", strings.Replace(timings, "6.12-example", "6.13-example", 1), bench, "host or build mismatch"},
		{"settings", timings, strings.Replace(bench, "GOGC=100", "GOGC=50", 1), "settings mismatch"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := releasePair(t, tc.timings, tc.bench)
			r := releaseJSON(t, 2, releaseBase, dir)
			if r.Compatible || r.Status != "invalid" || r.Regressions != 0 || len(r.Metrics) != 0 || !strings.Contains(r.Error, tc.want) {
				t.Fatalf("unexpected invalid report: %+v", r)
			}
			if out, stderr := runRelease(t, 2, releaseBase, dir); out != "" || !strings.Contains(stderr, tc.want) {
				t.Fatalf("expected only an error, got %q %q", out, stderr)
			}
		})
	}
}

func TestReleaseOptionalStreamAndNewAllocation(t *testing.T) {
	timings := releaseFixture(t, releaseBase, "latency.json")
	bench := releaseFixture(t, releaseBase, "bench.txt")
	plain, _, _ := strings.Cut(bench, "    scale_test.go")
	plain = strings.Replace(plain, "stream: yes", "stream: no", 1) + "benchmarks complete\n"
	base := releasePair(t, timings, plain)
	if r := releaseJSON(t, 2, base, releaseNext); !strings.Contains(r.Error, "--stream") || len(r.Metrics) != 0 {
		t.Fatalf("expected stream mismatch: %+v", r)
	}
	next := releasePair(t, timings, strings.ReplaceAll(plain, " 0 B/op", " 8 B/op"))
	r := releaseJSON(t, 1, "-alloc", "100", base, next)
	if len(r.Metrics) != 25 || r.Regressions != 1 || r.Metrics[20].Change != nil || r.Metrics[20].Delta != 8 || r.Metrics[20].Tolerance != 100 {
		t.Fatalf("expected one new allocation: %+v", r)
	}
}

func TestReleaseFlags(t *testing.T) {
	for _, arg := range []string{"-rss=-1", "-time=NaN", "-heap=+Inf", "-alloc=-5"} {
		if r := releaseJSON(t, 2, arg, releaseBase, releaseNext); !strings.Contains(r.Error, "tolerances") {
			t.Errorf("accepted %s: %+v", arg, r)
		}
	}
	if out, stderr := runRelease(t, 2, releaseBase); out != "" || !strings.Contains(stderr, "usage:") {
		t.Fatalf("expected usage: %q %q", out, stderr)
	}
	if _, stderr := runRelease(t, 0, "-h"); !strings.Contains(stderr, "-rss") || !strings.Contains(stderr, "-json") {
		t.Fatalf("incomplete help: %s", stderr)
	}
}
