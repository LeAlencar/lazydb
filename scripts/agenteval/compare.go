package main

import (
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
)

const comparisonHeader = "pair,side," + header
const comparisonLimit = 1 << 20

type comparison struct {
	Source         string        `json:"source"`
	BaselineAgent  string        `json:"baseline_agent"`
	CandidateAgent string        `json:"candidate_agent"`
	Pairs          int           `json:"pairs"`
	Overall        summary       `json:"overall"`
	Tasks          []taskSummary `json:"tasks"`
}

type taskSummary struct {
	Scenario string `json:"scenario"`
	Channel  string `json:"channel"`
	summary
}

type summary struct {
	AttemptsPerSide    int          `json:"attempts_per_side"`
	Baseline           counts       `json:"baseline"`
	Candidate          counts       `json:"candidate"`
	PassRateDelta      float64      `json:"pass_rate_delta"`
	MeanToolCallsDelta float64      `json:"mean_tool_calls_delta"`
	ElapsedMS          pairedMetric `json:"elapsed_ms"`
	InputTokens        pairedMetric `json:"input_tokens"`
	OutputTokens       pairedMetric `json:"output_tokens"`
	TotalTokens        pairedMetric `json:"total_tokens"`
}

type counts struct {
	Passed        int     `json:"passed"`
	PassRate      float64 `json:"pass_rate"`
	ToolCalls     int     `json:"tool_calls"`
	MeanToolCalls float64 `json:"mean_tool_calls"`
}

type pairedMetric struct {
	Baseline    metric `json:"baseline"`
	Candidate   metric `json:"candidate"`
	PairedDelta metric `json:"paired_delta"`
}

type metric struct {
	Measured int      `json:"measured"`
	Missing  int      `json:"missing"`
	Mean     *float64 `json:"mean"`
	sum      int64
}

func (m *metric) add(value int64) {
	m.Measured++
	m.sum += value
	mean := float64(m.sum) / float64(m.Measured)
	m.Mean = &mean
}

// Each side describes all its measurements. Only two measurements of the
// same task in the same pair can contribute to a difference.
func (m *pairedMetric) add(base, candidate *uint64) {
	if base != nil {
		m.Baseline.add(int64(*base))
	} else {
		m.Baseline.Missing++
	}
	if candidate != nil {
		m.Candidate.add(int64(*candidate))
	} else {
		m.Candidate.Missing++
	}
	if base != nil && candidate != nil {
		m.PairedDelta.add(int64(*candidate) - int64(*base))
	} else {
		m.PairedDelta.Missing++
	}
}

func (c *counts) add(r result, attempts int) {
	if r.Pass {
		c.Passed++
	}
	c.ToolCalls += r.ToolCalls
	c.PassRate = float64(c.Passed) / float64(attempts)
	c.MeanToolCalls = float64(c.ToolCalls) / float64(attempts)
}

func (s *summary) add(base, candidate result) {
	s.AttemptsPerSide++
	s.Baseline.add(base, s.AttemptsPerSide)
	s.Candidate.add(candidate, s.AttemptsPerSide)
	s.PassRateDelta = float64(s.Candidate.Passed-s.Baseline.Passed) / float64(s.AttemptsPerSide)
	s.MeanToolCallsDelta = float64(s.Candidate.ToolCalls-s.Baseline.ToolCalls) / float64(s.AttemptsPerSide)
	s.ElapsedMS.add(base.ElapsedMS, candidate.ElapsedMS)
	s.InputTokens.add(base.InputTokens, candidate.InputTokens)
	s.OutputTokens.add(base.OutputTokens, candidate.OutputTokens)
	s.TotalTokens.add(base.TotalTokens, candidate.TotalTokens)
}

func compare(in io.Reader) (comparison, error) {
	bounded := &io.LimitedReader{R: in, N: comparisonLimit + 1}
	reader := csv.NewReader(bounded)
	names, err := reader.Read()
	if err != nil || !slices.Equal(names, strings.Split(comparisonHeader, ",")) {
		return comparison{}, errors.New("expected the comparison CSV header")
	}
	var out comparison
	for _, s := range scenarios {
		out.Tasks = append(out.Tasks, taskSummary{Scenario: s.name, Channel: s.channel})
	}
	for pair := 1; ; pair++ {
		id := strconv.Itoa(pair)
		base, err := readSheet(reader, id, "baseline")
		if err == io.EOF {
			if bounded.N == 0 || out.Pairs == 0 {
				return comparison{}, errors.New("empty or oversized comparison")
			}
			return out, nil
		}
		if err != nil {
			return comparison{}, fmt.Errorf("pair %d baseline: %w", pair, err)
		}
		candidate, err := readSheet(reader, id, "candidate")
		if err == io.EOF {
			return comparison{}, fmt.Errorf("pair %d missing candidate", pair)
		}
		if err != nil {
			return comparison{}, fmt.Errorf("pair %d candidate: %w", pair, err)
		}
		if pair == 1 {
			out.Source, out.BaselineAgent, out.CandidateAgent = base.Source, base.Agent, candidate.Agent
		}
		if base.Source != out.Source || candidate.Source != out.Source ||
			base.Agent != out.BaselineAgent || candidate.Agent != out.CandidateAgent ||
			(out.Source == "observed" && base.Agent == candidate.Agent) {
			return comparison{}, fmt.Errorf("pair %d: inconsistent sources or agents", pair)
		}
		for i, r := range base.Results {
			out.Overall.add(r, candidate.Results[i])
			out.Tasks[i].add(r, candidate.Results[i])
		}
		out.Pairs++
	}
}
