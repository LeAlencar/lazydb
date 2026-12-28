package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
)

func samplePairs(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile("testdata/simulated-pairs.csv")
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestEvaluationCompare(t *testing.T) {
	input := samplePairs(t)
	var first, second, stderr bytes.Buffer
	for _, dst := range []*bytes.Buffer{&first, &second} {
		if run(strings.NewReader(input), dst, &stderr, "compare") != 0 || stderr.Len() != 0 {
			t.Fatalf("comparison failed: %s", stderr.String())
		}
	}
	if !bytes.Equal(first.Bytes(), second.Bytes()) {
		t.Fatal("comparison changed between runs")
	}
	var got comparison
	if err := json.Unmarshal(first.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Source != "simulated" || got.BaselineAgent != "fixture" || got.CandidateAgent != "fixture" ||
		got.Pairs != 2 || len(got.Tasks) != 5 {
		t.Fatal("incorrect comparison provenance or dimensions")
	}
	for i, task := range got.Tasks {
		if task.Scenario != scenarios[i].name || task.Channel != scenarios[i].channel || task.AttemptsPerSide != 2 {
			t.Fatalf("incorrect task identity or denominator at index %d", i)
		}
	}
	all := got.Overall
	if all.AttemptsPerSide != 10 || all.Baseline != (counts{8, 0.8, 20, 2}) ||
		all.Candidate != (counts{9, 0.9, 18, 1.8}) || all.PassRateDelta != 0.1 || all.MeanToolCallsDelta != -0.2 {
		t.Fatal("incorrect overall pass rates or calls")
	}
	if all.ElapsedMS.Baseline.Measured != 10 || *all.ElapsedMS.Baseline.Mean != 2325 ||
		all.ElapsedMS.Candidate.Missing != 1 || *all.ElapsedMS.PairedDelta.Mean != -200.0/9 ||
		all.TotalTokens.PairedDelta.Measured != 7 || all.TotalTokens.PairedDelta.Missing != 3 {
		t.Fatal("expected paired measurements across all attempts, including failures")
	}
	discovery, relationship, export, truncation := got.Tasks[0], got.Tasks[1], got.Tasks[2], got.Tasks[3]
	if discovery.MeanToolCallsDelta != -0.5 || *discovery.ElapsedMS.PairedDelta.Mean != -100 ||
		discovery.InputTokens.Candidate.Measured != 1 || discovery.OutputTokens.Candidate.Measured != 2 ||
		*discovery.OutputTokens.PairedDelta.Mean != -4 || discovery.TotalTokens.Candidate.Missing != 1 {
		t.Fatal("expected independent latency, call and token summaries")
	}
	if truncation.Baseline.Passed != 0 || truncation.Candidate.Passed != 2 || truncation.PassRateDelta != 1 ||
		export.PassRateDelta != -0.5 || *export.ElapsedMS.Baseline.Mean != 4100 ||
		*export.ElapsedMS.Candidate.Mean != 4100 || *export.ElapsedMS.PairedDelta.Mean != 100 {
		t.Fatal("missing time must fail the task and be excluded from paired latency")
	}
	// Both sides have a measurement, but never for the same repetition.
	inputs := relationship.InputTokens
	if *inputs.Baseline.Mean != 440 || *inputs.Candidate.Mean != 500 || inputs.PairedDelta.Measured != 0 ||
		inputs.PairedDelta.Missing != 2 || inputs.PairedDelta.Mean != nil {
		t.Fatal("unmatched token counts cannot support a delta")
	}
	if export.TotalTokens.Baseline.Mean != nil || export.TotalTokens.Candidate.Measured != 1 ||
		*export.TotalTokens.Candidate.Mean != 0 || !strings.Contains(first.String(), `"measured":0,"missing":2,"mean":null`) {
		t.Fatal("expected explicit null for no measurements and zero for measured zero")
	}
}

func TestEvaluationCompareLabels(t *testing.T) {
	// Synthetic rows exercise provenance rules in memory only.
	for _, agents := range [][2]string{{"codex", "claude"}, {"claude", "codex"}} {
		input := strings.NewReplacer(
			"baseline,simulated,fixture", "baseline,observed,"+agents[0],
			"candidate,simulated,fixture", "candidate,observed,"+agents[1],
		).Replace(samplePairs(t))
		got, err := compare(strings.NewReader(input))
		if err != nil || got.Source != "observed" || got.BaselineAgent != agents[0] ||
			got.CandidateAgent != agents[1] || got.Pairs != 2 {
			t.Fatal("expected consistent labels for both sides")
		}
	}
}

func TestEvaluationCompareSinglePair(t *testing.T) {
	input, _, _ := strings.Cut(samplePairs(t), "2,baseline,")
	input = strings.Replace(input, "2100,300", "4294967295,4294967295", 1)
	input = strings.Replace(input, "1800,270", "0,0", 1)
	input = strings.Replace(input, "help ping tables", "", 1)
	input = strings.ReplaceAll(input, "\n", "\r\n")
	got, err := compare(strings.NewReader(input))
	if err != nil || got.Pairs != 1 {
		t.Fatal("expected one complete pair")
	}
	discovery := got.Tasks[0]
	if discovery.Baseline.Passed != 0 || discovery.Candidate.Passed != 0 ||
		discovery.Candidate.ToolCalls != 0 || discovery.MeanToolCallsDelta != -4 ||
		*discovery.ElapsedMS.PairedDelta.Mean != -4294967295 || *discovery.InputTokens.PairedDelta.Mean != -4294967295 {
		t.Fatal("failed tasks must retain zero calls and full signed metric differences")
	}
}

func TestEvaluationCompareRejectsInvalidSheets(t *testing.T) {
	valid := samplePairs(t)
	change := func(from, to string) string { return strings.Replace(valid, from, to, 1) }
	second := strings.Index(valid, "2,baseline")
	observed := strings.NewReplacer(
		"baseline,simulated,fixture", "baseline,observed,codex",
		"candidate,simulated,fixture", "candidate,observed,claude",
	).Replace(valid)
	const private = "SYNTHETIC_PRIVATE_MARKER"
	for name, input := range map[string]string{
		"single mode":     sample(t),
		"no pairs":        comparisonHeader + "\n",
		"wrong header":    change("pair", private),
		"wrong side":      change("baseline", private),
		"skipped pair":    strings.ReplaceAll(valid, "\n2,", "\n3,"),
		"duplicate pair":  valid + valid[second:],
		"wrong partner":   change("2,candidate", "1,candidate"),
		"missing partner": valid[:strings.Index(valid, "2,candidate")],
		"missing task":    valid[:strings.LastIndex(valid, "2,candidate")],
		"repeated task":   change("relationship", "discovery"),
		"extra field":     change("342", "342,"+private),
		"unsafe text":     change("extra", private),
		"bad checks":      change("mask_0", private),
		"bad metric":      change("300", private),
		"malformed tail":  valid + "\"" + private,
		"mixed sources":   strings.ReplaceAll(valid, "candidate,simulated,fixture", "candidate,observed,codex"),
		"source change":   valid[:second] + observed[strings.Index(observed, "2,baseline"):],
		"same agent":      strings.ReplaceAll(observed, "claude", "codex"),
		"agent swap": strings.NewReplacer("2,baseline,observed,codex", "2,baseline,observed,claude",
			"2,candidate,observed,claude", "2,candidate,observed,codex").Replace(observed),
		"oversized sheet": change("help", strings.Repeat(" ", sheetLimit)+"help"),
		"oversized batch": valid + strings.Repeat("\n", comparisonLimit+1-len(valid)),
	} {
		t.Run(name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			if run(strings.NewReader(input), &stdout, &stderr, "compare") != 1 || stdout.Len() != 0 ||
				stderr.Len() == 0 || strings.Contains(stderr.String(), private) {
				t.Fatal("expected a sanitized error and no partial report")
			}
		})
	}
}

type failedOutput struct{}

func (failedOutput) Write([]byte) (int, error) { return 0, errors.New("private") }

func TestEvaluationCompareErrors(t *testing.T) {
	var stderr bytes.Buffer
	if run(strings.NewReader(samplePairs(t)), failedOutput{}, &stderr, "compare") != 1 ||
		stderr.String() != "could not write evaluation report\n" {
		t.Fatal("expected sanitized output error")
	}
	for _, args := range [][]string{{"private"}, {"compare", "private"}} {
		var stdout, stderr bytes.Buffer
		if run(strings.NewReader(samplePairs(t)), &stdout, &stderr, args...) != 1 ||
			stdout.Len() != 0 || !strings.HasPrefix(stderr.String(), "usage:") || strings.Contains(stderr.String(), "private") {
			t.Fatal("expected sanitized usage error")
		}
	}
}
