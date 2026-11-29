package check

import (
	"math"
	"testing"
)

func TestNDCG(t *testing.T) {
	qrels := map[string]map[string]int{"q1": {"a": 1, "b": 1}, "q2": {"x": 2}}
	run := map[string][]string{"q1": {"a", "z", "b"}, "q2": {"y"}}
	// q1: dcg = 1 + 1/log2(4) = 1.5, idcg = 1 + 1/log2(3); q2: 0.
	want := (1.5 / (1 + 1/math.Log2(3))) / 2
	if got := NDCG(run, qrels, 10); math.Abs(got-want) > 1e-9 {
		t.Fatalf("NDCG = %v, want %v", got, want)
	}
}
