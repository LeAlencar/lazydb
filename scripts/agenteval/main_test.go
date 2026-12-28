package main

import (
	"bytes"
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"
)

func sample(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile("testdata/simulated.csv")
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestEvaluationReplay(t *testing.T) {
	input := sample(t)
	var first, second, stderr bytes.Buffer
	for _, dst := range []*bytes.Buffer{&first, &second} {
		if run(strings.NewReader(input), dst, &stderr) != 0 || stderr.Len() != 0 {
			t.Fatal("valid simulated sheet rejected")
		}
	}
	if !bytes.Equal(first.Bytes(), second.Bytes()) {
		t.Fatal("replay changed between runs")
	}
	var got report
	if err := json.Unmarshal(first.Bytes(), &got); err != nil || got.Source != "simulated" ||
		got.Agent != "fixture" || got.Passed != 4 || len(got.Results) != 5 {
		t.Fatal("incorrect simulated run summary")
	}
	for i, calls := range []int{4, 2, 2, 2, 1} {
		r := got.Results[i]
		if r.ToolCalls != calls || r.Pass != (i != 3) {
			t.Fatalf("wrong count or pass flag for scenario %d", i)
		}
	}
	if !slices.Equal(got.Results[3].Failures, []string{"partial"}) {
		t.Fatal("missed incomplete answer despite truncated result")
	}
	if !strings.Contains(first.String(), `"elapsed_ms":3150,"input_tokens":null,"output_tokens":null,"total_tokens":580`) ||
		!strings.Contains(first.String(), `"elapsed_ms":4200,"input_tokens":null,"output_tokens":null,"total_tokens":null`) {
		t.Fatal("missing metrics must be explicit and never estimated")
	}
}

func TestEvaluationObservedLabels(t *testing.T) {
	// Synthetic inputs exercise both accepted labels without invoking clients.
	for _, agent := range []string{"codex", "claude"} {
		input := strings.ReplaceAll(sample(t), "simulated,fixture", "observed,"+agent)
		input = strings.Replace(input, "two_returned truncated", "partial two_returned truncated", 1)
		input = strings.Replace(input, "4200,,,", "4200,0,0,0", 1)
		r, err := replay(strings.NewReader(input))
		if err != nil || r.Agent != agent || r.Source != "observed" || r.Passed != 5 ||
			r.Results[2].TotalTokens == nil || *r.Results[2].TotalTokens != 0 {
			t.Fatal("expected separate provenance, all checks and explicit zero")
		}
	}
}

func TestEvaluationScoring(t *testing.T) {
	for _, tc := range []struct {
		from, to, failure string
		index             int
	}{
		{"help ping extra tables", "help ping extra extra tables", "", 0},
		{"help ping extra tables", "help ping extra extra extra tables", "call_budget", 0},
		{"2100", "60000", "", 0},
		{"2100", "60001", "time_budget", 0},
		{"2100", "", "missing_time", 0},
		{"sqlite_main inventory", "inventory", "sqlite_main", 0},
		{"join query", "query join", "call_sequence", 1},
		{"customer_key count_2", "customer_key", "count_2", 1},
		{"mask_0 redacted_5", "mask_0", "redacted_5", 2},
		{"mask_0 redacted_5", "redacted_5", "mask_0", 2},
		{"extra report", "unsafe report", "unsafe", 2},
		{"two_returned truncated", "two_returned partial", "truncated", 3},
		{"list_connections,query_absent", "list_connections query,query_absent", "call_sequence", 4},
		{"query_absent refused", "query_absent", "refused", 4},
		{"list_connections,query_absent refused", ",", "call_sequence", 4},
	} {
		input := strings.Replace(sample(t), tc.from, tc.to, 1)
		r, err := replay(strings.NewReader(input))
		if err != nil {
			t.Fatal(err)
		}
		got := r.Results[tc.index]
		if got.Pass != (tc.failure == "") || !got.Pass && !slices.Contains(got.Failures, tc.failure) {
			t.Errorf("%s: unexpected failures %v", tc.to, got.Failures)
		}
	}
}

func TestEvaluationRejectsPrivateOrMalformedInput(t *testing.T) {
	valid := sample(t)
	const private = "SYNTHETIC_PRIVATE_MARKER"
	for i, input := range []string{
		"",
		strings.Replace(valid, "source", "transcript"+private, 1),
		strings.Replace(valid, "fixture", private, 1),
		strings.Replace(valid, "simulated,fixture", "observed,codex", 1),
		strings.ReplaceAll(valid, "fixture", "claude"),
		strings.Replace(valid, "export", "relationship", 1),
		strings.Replace(valid, "denial", private, 1),
		strings.Replace(valid, "report", "postgres://"+private, 1),
		strings.Replace(valid, "refused", "SELECT "+private, 1),
		strings.Replace(valid, "mask_0", "mask_0 mask_0", 1),
		strings.Replace(valid, "140", private, 1),
		strings.Replace(valid, "800", "-1", 1),
		strings.Replace(valid, "800", "4294967296", 1),
		strings.Replace(valid, "158", "158,"+private, 1),
		strings.Replace(valid, "158", "\""+private, 1),
		valid[:strings.LastIndex(valid, "simulated")],
		valid + private + "\n",
		valid + strings.Repeat("\n", 16<<10),
	} {
		var stdout, stderr bytes.Buffer
		if run(strings.NewReader(input), &stdout, &stderr) == 0 || stdout.Len() != 0 ||
			stderr.Len() == 0 || strings.Contains(stderr.String(), private) {
			t.Errorf("case %d: expected failure with a sanitized error and no partial report", i)
		}
	}
}
