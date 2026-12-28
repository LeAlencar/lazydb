package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Check the published fixture's format without asserting any observed time.
func TestSavedCapture(t *testing.T) {
	if _, err := load("testdata/v0.6.0.json"); err != nil {
		t.Fatal(err)
	}
}

func synthetic() capture {
	r := capture{
		Version: "v1", Revision: "base", Fixture: fixture, Rounds: rounds, Moves: moves,
		Host: host{Kernel: "6.12", Arch: "amd64", CPU: "example", CPUs: 4, Toolchain: "go1.26", Build: "standard"},
	}
	for i := rounds; i > 0; i-- {
		s := sample{Discovery: int64(i) * 1e6, Frame: 30e6, DiscoveryRSS: 4000, DemoRSS: 8000}
		for j := range moves {
			s.Keys = append(s.Keys, int64((i-1)*moves+j+1)*1e6)
		}
		r.Samples = append(r.Samples, s)
	}
	return r
}

func save(t *testing.T, r capture) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "run.json")
	data, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestSummaryAndDeltas(t *testing.T) {
	if median, p95 := summary([]int64{9, 3, 2}); median != 3 || p95 != 9 {
		t.Fatalf("median %v, p95 %v", median, p95)
	}
	base, next := synthetic(), synthetic()
	next.Version, next.Revision = "v2", "next"
	for i := range next.Samples {
		s := &next.Samples[i]
		s.Discovery *= 2
		s.DiscoveryRSS -= 400
		if i < 2 {
			s.DemoRSS += 1000
		}
	}
	var out strings.Builder
	if err := run([]string{"compare", save(t, base), save(t, next)}, &out); err != nil {
		t.Fatal(err)
	}
	report := strings.Join(strings.Fields(out.String()), " ")
	for _, want := range []string{
		"v1 (base) -> v2 (next)",
		"CLI discovery 20 median ms 10.500 21.000 +10.500 +100.00%",
		"CLI discovery 20 p95 ms 19.000 38.000 +19.000 +100.00%",
		"First demo frame 20 p95 ms 30.000 30.000 +0.000 +0.00%",
		"Arrow to selection 240 median ms 120.500 120.500",
		"Arrow to selection 240 p95 ms 228.000 228.000",
		"CLI peak RSS 20 median KiB 4000.000 3600.000 -400.000 -10.00%",
		"Demo peak RSS 20 median KiB 8000.000 8000.000 +0.000 +0.00%",
		"Demo peak RSS 20 p95 KiB 8000.000 9000.000 +1000.000 +12.50%",
	} {
		if !strings.Contains(report, want) {
			t.Errorf("missing %q in\n%s", want, out.String())
		}
	}
}

func TestRejectIncompatibleOrIncomplete(t *testing.T) {
	base := save(t, synthetic())
	for _, tc := range []struct {
		edit func(*capture)
		want string
	}{
		{func(r *capture) { r.Host.CPU = "" }, "metadata"},
		{func(r *capture) { r.Host.Toolchain += ".1" }, "mismatch"},
		{func(r *capture) { r.Host.CPUs++ }, "mismatch"},
		{func(r *capture) { r.Host.Build = "other" }, "mismatch"},
		{func(r *capture) { r.Version = "" }, "version"},
		{func(r *capture) { r.Fixture = "cold" }, "fixture"},
		{func(r *capture) { r.Rounds-- }, "counts"},
		{func(r *capture) { r.Samples = r.Samples[1:] }, "got 19 samples"},
		{func(r *capture) { r.Samples[5].Keys = nil }, "round 6"},
		{func(r *capture) { r.Samples[2].Keys = append(r.Samples[2].Keys, 1) }, "round 3"},
		{func(r *capture) { r.Samples[0].Keys[0] = -1 }, "round 1"},
		{func(r *capture) { r.Samples[0].Frame = 0 }, "round 1"},
		{func(r *capture) { r.Samples[1].DiscoveryRSS = 0 }, "round 2"},
		{func(r *capture) { r.Samples[3].DemoRSS = -1 }, "round 4"},
	} {
		next := synthetic()
		tc.edit(&next)
		var out strings.Builder
		err := run([]string{"compare", base, save(t, next)}, &out)
		if err == nil || !strings.Contains(err.Error(), tc.want) || out.Len() > 0 {
			t.Errorf("expected %q before comparison, got %v and %q", tc.want, err, out.String())
		}
	}
	data, err := os.ReadFile(base)
	if err != nil {
		t.Fatal(err)
	}
	for _, raw := range [][]byte{data[:len(data)-1], append(data, data...)} {
		if err := os.WriteFile(base, raw, 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := load(base); err == nil {
			t.Error("accepted incomplete or concatenated captures")
		}
	}
}

func TestSelectionNeedsUsableFrameAndUpdatedRecord(t *testing.T) {
	const frame = "main.orders  7 rows\n 101   paid\n›  102  2  154.25\nRECORD    2/7\nSão Paulo   211.25\nctrl+k palette"
	if !selected(frame, 2) || selected(frame, 1) {
		t.Fatal("wrong selected order")
	}
	for _, cue := range []string{"›", "RECORD    2/7", "7 rows", "211.25", "ctrl+k palette"} {
		if selected(strings.Replace(frame, cue, "", 1), 2) {
			t.Errorf("accepted partial frame without %q", cue)
		}
	}
}
