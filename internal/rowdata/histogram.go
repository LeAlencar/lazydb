package rowdata

import (
	"math/big"
	"sort"
)

// Bin includes Lower and excludes Upper, except that the last bin includes
// the maximum. A constant sample has a single closed bin.
type Bin struct {
	Lower, Upper string
	Count        int
}

// Use exact boundaries even for negative decimals, very small exponents or
// adjacent integers outside the float64 range. Eighths always terminate for
// the finite decimal inputs accepted by stats.
func histogram(points []*big.Rat, low, high *big.Rat) []Bin {
	if low.Cmp(high) == 0 {
		value := exactString(low)
		return []Bin{{Lower: value, Upper: value, Count: len(points)}}
	}
	const n = 8
	step := new(big.Rat).Sub(high, low)
	step.Quo(step, big.NewRat(n, 1))
	var upper [n]*big.Rat
	bins := make([]Bin, n)
	edge, label := low, exactString(low)
	for i := range bins {
		edge = new(big.Rat).Add(edge, step)
		upper[i] = edge
		bins[i].Lower = label
		label = exactString(edge)
		bins[i].Upper = label
	}
	for _, point := range points {
		i := sort.Search(n-1, func(i int) bool { return point.Cmp(upper[i]) < 0 })
		bins[i].Count++
	}
	return bins
}
