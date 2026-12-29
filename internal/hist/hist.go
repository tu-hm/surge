package hist

import (
	"math"
	"time"
)

const (
	Growth = 0.01
	NBuckets = 2000
)

type Hist struct {
	counts [NBuckets]int64
	total int64
	max time.Duration
}

func bucketOf(d time.Duration) int {
	us := float64(d) / float64(time.Microsecond)
	if us < 1 {
		us = 1
	} 
	i := int(math.Log(us) / math.Log(1+Growth))
	if i >= NBuckets {
		i = NBuckets - 1
	}
	return i
}

func (h *Hist) Record(d time.Duration) {
	i := bucketOf(d)	
	h.counts[i]++
	h.total++
	if d > h.max {
		h.max = d
	}
}

func (h *Hist) Merge(o *Hist) {
	for i := range h.counts {
		h.counts[i] += o.counts[i]
	}
	h.total += o.total
	if o.max > h.max {
		h.max = o.max
	}
}

func (h *Hist) Percentile(p float64) time.Duration {
	if h.total == 0 {
		return 0
	}
	
	target := int64(math.Ceil(p / 100 * float64(h.total)))
	var seen int64
	for i, c := range h.counts {
		seen += c
		if seen >= target {
			mid := time.Duration(math.Pow(1+Growth, float64(i)+0.5) * float64(time.Microsecond))
			return min(mid, h.max)
		}
	}
	return h.max
}

func (h *Hist) Total() int64 {
	return h.total
}

func (h *Hist) Max() time.Duration {
	return h.max
}