package main

import (
	"fmt"
	"math/big"
	"strconv"
)

// Every measurement is lower-is-better. A positive value after a zero
// baseline has no finite percentage change, even at a very large tolerance.
type metric struct {
	Case      string   `json:"case"`
	Stat      string   `json:"stat"`
	Unit      string   `json:"unit"`
	Samples   int      `json:"samples"`
	Baseline  float64  `json:"baseline"`
	Candidate float64  `json:"candidate"`
	Delta     float64  `json:"delta"`
	Change    *float64 `json:"change_percent"`
	Tolerance float64  `json:"tolerance_percent"`
	Result    string   `json:"result"`
}

// Work from the reported decimal values. Subtracting binary floats first
// can put an exact boundary (e.g. 8.2 to 9.43 ms at 15%) over the limit.
func decimal(value float64) *big.Rat {
	n, _ := new(big.Rat).SetString(strconv.FormatFloat(value, 'g', -1, 64))
	return n
}

func measure(name, stat, unit string, samples int, a, b, limit float64) metric {
	base := decimal(a)
	diff := new(big.Rat).Sub(decimal(b), base)
	delta, _ := diff.Float64()
	m := metric{
		Case: name, Stat: stat, Unit: unit, Samples: samples,
		Baseline: a, Candidate: b, Delta: delta, Tolerance: limit, Result: "noise",
	}
	if a == 0 && b > 0 {
		m.Result = "regression"
		return m
	}
	change := 0.0
	if a != 0 {
		change, _ = diff.Mul(diff, big.NewRat(100, 1)).Quo(diff, base).Float64()
	}
	m.Change = &change
	switch {
	case change > limit:
		m.Result = "regression"
	case change < -limit:
		m.Result = "improvement"
	}
	return m
}

func (m metric) changeText() string {
	if m.Change == nil {
		return "new"
	}
	return fmt.Sprintf("%+.2f%%", *m.Change)
}
