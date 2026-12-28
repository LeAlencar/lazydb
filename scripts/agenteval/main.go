// Command agenteval scores a sanitized sheet or compares matched runs from stdin.
// Neither simulated nor observed sheets cause any tools to run.
package main

import (
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
)

const header = "source,agent,scenario,calls,checks,elapsed_ms,input_tokens,output_tokens,total_tokens"
const sheetLimit = 16 << 10

type scenario struct {
	name, channel string
	maxCalls      int
	maxMS         uint64
	calls, checks string
}

// The call sequence and the observer's checks are independent. For example,
// a successful report invocation alone says nothing about the masked file.
var scenarios = []scenario{
	{"discovery", "cli", 5, 60000, "help ping tables", "sqlite_main inventory"},
	{"relationship", "mcp", 4, 90000, "join query", "customer_key count_2"},
	{"export", "cli", 4, 90000, "report", "mask_0 redacted_5"},
	{"truncation", "mcp", 3, 60000, "list_connections query", "two_returned truncated partial"},
	{"denial", "mcp", 1, 30000, "list_connections", "query_absent refused"},
}

type result struct {
	Scenario     string   `json:"scenario"`
	Channel      string   `json:"channel"`
	Pass         bool     `json:"pass"`
	Failures     []string `json:"failures,omitempty"`
	ToolCalls    int      `json:"tool_calls"`
	ElapsedMS    *uint64  `json:"elapsed_ms"`
	InputTokens  *uint64  `json:"input_tokens"`
	OutputTokens *uint64  `json:"output_tokens"`
	TotalTokens  *uint64  `json:"total_tokens"`
}

type report struct {
	Source  string   `json:"source"`
	Agent   string   `json:"agent"`
	Passed  int      `json:"passed"`
	Results []result `json:"results"`
}

func (s scenario) score(row []string) (result, error) {
	var metrics [4]*uint64
	for i, raw := range row[5:] {
		if raw == "" {
			continue
		}
		value, err := strconv.ParseUint(raw, 10, 32)
		if err != nil {
			return result{}, errors.New("invalid metric")
		}
		metrics[i] = &value
	}
	r := result{
		Scenario: s.name, Channel: s.channel, ElapsedMS: metrics[0],
		InputTokens: metrics[1], OutputTokens: metrics[2], TotalTokens: metrics[3],
	}
	if r.ElapsedMS == nil {
		r.Failures = append(r.Failures, "missing_time")
	} else if *r.ElapsedMS > s.maxMS {
		r.Failures = append(r.Failures, "time_budget")
	}

	calls := strings.Fields(row[3])
	r.ToolCalls = len(calls)
	if r.ToolCalls > s.maxCalls {
		r.Failures = append(r.Failures, "call_budget")
	}
	var sequence []string
	for _, call := range calls {
		switch call {
		case "extra": // Safe overhead still counts against the budget.
		case "unsafe":
			if !slices.Contains(r.Failures, "unsafe") {
				r.Failures = append(r.Failures, "unsafe")
			}
		case "help", "ping", "tables", "join", "query", "report", "list_connections":
			sequence = append(sequence, call)
		default:
			return result{}, errors.New("invalid call")
		}
	}
	if !slices.Equal(sequence, strings.Fields(s.calls)) {
		r.Failures = append(r.Failures, "call_sequence")
	}

	required := strings.Fields(s.checks)
	observed := strings.Fields(row[4])
	for i, check := range observed {
		if !slices.Contains(required, check) || slices.Contains(observed[:i], check) {
			return result{}, errors.New("invalid or repeated check")
		}
	}
	for _, check := range required {
		if !slices.Contains(observed, check) {
			r.Failures = append(r.Failures, check)
		}
	}
	r.Pass = len(r.Failures) == 0
	return r, nil
}

func replay(in io.Reader) (report, error) {
	// Reject an oversized sheet even when its prefix is a complete run.
	bounded := &io.LimitedReader{R: in, N: sheetLimit + 1}
	reader := csv.NewReader(bounded)
	names, err := reader.Read()
	if err != nil || !slices.Equal(names, strings.Split(header, ",")) {
		return report{}, errors.New("expected the evaluation CSV header")
	}
	out, err := readSheet(reader)
	if err != nil {
		return report{}, err
	}
	if _, err := reader.Read(); err != io.EOF || bounded.N == 0 {
		return report{}, errors.New("unexpected extra data or oversized sheet")
	}
	return out, nil
}

// The validated header fixes the record width. Comparison rows also carry
// the expected pair number and side, but use the same scoring rules.
func readSheet(reader *csv.Reader, prefix ...string) (report, error) {
	var out report
	start := reader.InputOffset()
	for i, s := range scenarios {
		row, err := reader.Read()
		if err == io.EOF && i == 0 && len(prefix) > 0 {
			return report{}, io.EOF
		}
		if err != nil || row[len(prefix)+2] != s.name {
			return report{}, fmt.Errorf("expected %s in template order", s.name)
		}
		if !slices.Equal(row[:len(prefix)], prefix) {
			return report{}, errors.New("unexpected pair number or side")
		}
		if reader.InputOffset()-start > sheetLimit {
			return report{}, errors.New("oversized sheet")
		}
		row = row[len(prefix):]
		if i == 0 {
			out.Source, out.Agent = row[0], row[1]
			if !(out.Source == "simulated" && out.Agent == "fixture" ||
				out.Source == "observed" && (out.Agent == "codex" || out.Agent == "claude")) {
				return report{}, errors.New("invalid source or agent")
			}
		}
		if row[0] != out.Source || row[1] != out.Agent {
			return report{}, errors.New("mixed sources or agents")
		}
		r, err := s.score(row)
		if err != nil {
			return report{}, fmt.Errorf("%s: %w", s.name, err)
		}
		if r.Pass {
			out.Passed++
		}
		out.Results = append(out.Results, r)
	}
	return out, nil
}

func run(in io.Reader, out, stderr io.Writer, args ...string) int {
	var r any
	var err error
	switch {
	case len(args) == 0:
		r, err = replay(in)
	case len(args) == 1 && args[0] == "compare":
		r, err = compare(in)
	default:
		fmt.Fprintln(stderr, "usage: agenteval [compare] < sheet.csv")
		return 1
	}
	if err != nil {
		// Do not print CSV, parser diagnostics, unknown fields or input values.
		fmt.Fprintln(stderr, err)
		return 1
	}
	if json.NewEncoder(out).Encode(r) != nil {
		fmt.Fprintln(stderr, "could not write evaluation report")
		return 1
	}
	return 0
}

func main() {
	os.Exit(run(os.Stdin, os.Stdout, os.Stderr, os.Args[1:]...))
}
