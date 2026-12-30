package hist

import (
	"encoding/json"
	"fmt"
	"time"
)

func (h *Hist) Buckets() map[int]int64 {
	out := map[int]int64{}
	for i, n := range h.counts {
		if n > 0 {
			out[i] = n
		}
	}
	return out
}

func (h *Hist) AddBucket(i int, n int64) error {
	if i < 0 || i >= NBuckets || n < 0 {
		return fmt.Errorf("histogram: bad bucket %d with count %d", i, n)
	}
	h.counts[i] += n
	h.total += n
	return nil
}

type wire struct {
	Growth   float64       `json:"growth"`
	NBuckets int           `json:"n_buckets"`
	Buckets  map[int]int64 `json:"buckets"`
	Max      time.Duration `json:"max_ns"`
}

func (h *Hist) MarshalJSON() ([]byte, error) {
	return json.Marshal(wire{Growth, NBuckets, h.Buckets(), h.max})
}

func (h *Hist) UnmarshalJSON(raw []byte) error {
	var w wire
	if err := json.Unmarshal(raw, &w); err != nil {
		return err
	}
	if w.Growth != Growth || w.NBuckets != NBuckets {
		return fmt.Errorf("histogram: built with growth %v and %d buckets, want %v and %d (different surge versions?)",
			w.Growth, w.NBuckets, Growth, NBuckets)
	}
	*h = Hist{max: w.Max}
	for i, n := range w.Buckets {
		if err := h.AddBucket(i, n); err != nil {
			return err
		}
	}
	return nil
}
