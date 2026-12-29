package hist

import (
	"math"
	"math/rand/v2"
	"slices"
	"testing"
	"time"
)

func sample(r *rand.Rand) time.Duration {
	if r.Float64() < 0.95 {
		ms := max(0.1, 5+r.NormFloat64())
		return time.Duration(ms * float64(time.Millisecond))
	}
	return time.Duration(r.ExpFloat64() * 500 * float64(time.Millisecond))
}

func TestPercentilesWithin1Percent(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	var h Hist
	all := make([]time.Duration, 1_000_000)
	for i := range all {
		all[i] = sample(r)
		h.Record(all[i])
	}
	slices.Sort(all)
	for _, p := range []float64{50, 90, 95, 99, 99.9} {
		exact := all[int(math.Ceil(p/100*float64(len(all))))-1]
		got := h.Percentile(p)
		off := math.Abs(float64(got-exact)) / float64(exact)
		if off > 0.01 {
			t.Errorf("p%v: got %v, exact %v (%.2f%% off)", p, got, exact, off*100)
		}
	}
}

func TestMergeEqualsSingle(t *testing.T) {
	r := rand.New(rand.NewPCG(3, 4))
	var a, b, all Hist
	for i := 0; i < 100_000; i++ {
		d := sample(r)
		all.Record(d)
		if i%2 == 0 {
			a.Record(d)
		} else {
			b.Record(d)
		}
	}
	a.Merge(&b)
	if a != all {
		t.Fatal("merged histogram differs from recording everything into one")
	}
}

func TestPercentileEdges(t *testing.T) {
	var h Hist
	if got := h.Percentile(99); got != 0 {
		t.Errorf("empty: got %v, want 0", got)
	}

	h.Record(time.Nanosecond)
	if got := h.Percentile(50); got != time.Nanosecond {
		t.Errorf("1ns: got %v, want it capped at the max", got)
	}

	h.Record(time.Hour)
	if got := h.Percentile(100); got < 400*time.Second || got > time.Hour {
		t.Errorf("1h: got %v, want the last bucket", got)
	}
	if h.Max() != time.Hour || h.Total() != 2 {
		t.Errorf("max %v, total %d; want 1h, 2", h.Max(), h.Total())
	}
}
