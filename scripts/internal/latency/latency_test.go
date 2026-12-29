package latency

import "testing"

func TestSummaryOddSampleCount(t *testing.T) {
	if median, p95 := summary([]int64{9, 3, 2}); median != 3 || p95 != 9 {
		t.Fatalf("median %v, p95 %v", median, p95)
	}
}
