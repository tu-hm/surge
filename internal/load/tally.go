package load

import (
	"encoding/json"
	"sync"
	"time"

	"github.com/tu-hm/surge/internal/hist"
)

type tally struct {
	ok, failed     hist.Hist
	total, dropped int64
	classes        map[string]int64
	codes          map[int]int64
	byRequest      map[string]*requestStats
	maxLag         time.Duration

	conns, noPorts, noFiles int64
}

type requestStats struct {
	ok            hist.Hist
	total, errors int64
}

func (t *tally) add(lat time.Duration, res result) {
	t.total++
	bump(&t.classes, res.class, 1)
	if res.code != 0 {
		bump(&t.codes, res.code, 1)
	}
	if res.name != "" {
		t.request(res.name).add(lat, res.class)
	}
	switch res.class {
	case "interrupted":
	case "ok", "3xx":
		t.ok.Record(lat)
	default:
		t.failed.Record(lat)
	}
}

func (r *requestStats) add(lat time.Duration, class string) {
	r.total++
	switch class {
	case "interrupted":
	case "ok", "3xx":
		r.ok.Record(lat)
	default:
		r.errors++
	}
}

func (t *tally) request(name string) *requestStats {
	r := t.byRequest[name]
	if r == nil {
		r = &requestStats{}
		if t.byRequest == nil {
			t.byRequest = map[string]*requestStats{}
		}
		t.byRequest[name] = r
	}
	return r
}

func (t *tally) merge(o *tally) {
	t.ok.Merge(&o.ok)
	t.failed.Merge(&o.failed)
	t.total += o.total
	t.dropped += o.dropped
	for class, n := range o.classes {
		bump(&t.classes, class, n)
	}
	for code, n := range o.codes {
		bump(&t.codes, code, n)
	}
	for name, from := range o.byRequest {
		to := t.request(name)
		to.ok.Merge(&from.ok)
		to.total += from.total
		to.errors += from.errors
	}
	t.maxLag = max(t.maxLag, o.maxLag)
	t.conns += o.conns
	t.noPorts += o.noPorts
	t.noFiles += o.noFiles
}

func (t *tally) done() int64 { return t.total - t.classes["interrupted"] }

func (t *tally) errorCount() int64 {
	var n int64
	for _, c := range errorClasses {
		n += t.classes[c]
	}
	return n
}

func bump[K comparable](m *map[K]int64, key K, n int64) {
	if *m == nil {
		*m = map[K]int64{}
	}
	(*m)[key] += n
}

const maxRecorders = 256

type recorder struct {
	mu       sync.Mutex
	t        tally
	inFlight int64
}

func (r *recorder) begin(lag time.Duration) {
	r.mu.Lock()
	r.inFlight++
	r.t.maxLag = max(r.t.maxLag, lag)
	r.mu.Unlock()
}

func (r *recorder) end(lat time.Duration, res result) {
	r.mu.Lock()
	r.inFlight--
	r.t.add(lat, res)
	r.mu.Unlock()
}

func (r *recorder) drop() {
	r.mu.Lock()
	r.t.dropped++
	r.mu.Unlock()
}

func (s *Stats) recorder(i int) *recorder {
	s.mu.Lock()
	defer s.mu.Unlock()
	i %= maxRecorders
	for len(s.recorders) <= i {
		s.recorders = append(s.recorders, &recorder{})
	}
	return s.recorders[i]
}

func (s *Stats) collect() (*tally, int64) {
	s.mu.Lock()
	recorders := s.recorders
	s.mu.Unlock()

	sum, inFlight := &tally{}, int64(0)
	for _, r := range recorders {
		r.mu.Lock()
		if r.t.total > 0 || r.t.dropped > 0 || r.t.maxLag > 0 {
			sum.merge(&r.t)
			r.t = tally{}
		}
		inFlight += r.inFlight
		r.mu.Unlock()
	}
	sum.conns, sum.noPorts, sum.noFiles = s.dialed.Swap(0), s.dialNoPort.Swap(0), s.dialNoFile.Swap(0)
	return sum, inFlight
}

type wireTally struct {
	OK        *hist.Hist             `json:"ok"`
	Failed    *hist.Hist             `json:"failed"`
	Total     int64                  `json:"total"`
	Dropped   int64                  `json:"dropped"`
	Classes   map[string]int64       `json:"classes,omitempty"`
	Codes     map[int]int64          `json:"codes,omitempty"`
	ByRequest map[string]wireRequest `json:"by_request,omitempty"`
	MaxLag    time.Duration          `json:"max_lag_ns"`
	Conns     int64                  `json:"connections"`
	NoPorts   int64                  `json:"no_ports,omitempty"`
	NoFiles   int64                  `json:"no_files,omitempty"`
}

type wireRequest struct {
	OK     *hist.Hist `json:"ok"`
	Total  int64      `json:"total"`
	Errors int64      `json:"errors"`
}

func (t *tally) wire() wireTally {
	w := wireTally{
		OK: &t.ok, Failed: &t.failed, Total: t.total, Dropped: t.dropped, Classes: t.classes, Codes: t.codes,
		ByRequest: map[string]wireRequest{}, MaxLag: t.maxLag, Conns: t.conns, NoPorts: t.noPorts, NoFiles: t.noFiles,
	}
	for name, r := range t.byRequest {
		w.ByRequest[name] = wireRequest{&r.ok, r.total, r.errors}
	}
	return w
}

func (w wireTally) tally() *tally {
	t := &tally{
		total: w.Total, dropped: w.Dropped, classes: w.Classes, codes: w.Codes,
		maxLag: w.MaxLag, conns: w.Conns, noPorts: w.NoPorts, noFiles: w.NoFiles,
	}
	if w.OK != nil {
		t.ok = *w.OK
	}
	if w.Failed != nil {
		t.failed = *w.Failed
	}
	for name, from := range w.ByRequest {
		r := t.request(name)
		r.total, r.errors = from.Total, from.Errors
		if from.OK != nil {
			r.ok = *from.OK
		}
	}
	return t
}

type Tick struct {
	Second   int
	At, Span time.Duration
	InFlight int64
	CPU      float64
	Final    *Final

	tally *tally
}

type Final struct {
	Sending time.Duration `json:"sending_ns"`
	Elapsed time.Duration `json:"elapsed_ns"`
	Stopped bool          `json:"stopped"`
}

type wireTick struct {
	Second   int           `json:"second"`
	At       time.Duration `json:"at_ns"`
	Span     time.Duration `json:"span_ns"`
	InFlight int64         `json:"in_flight"`
	CPU      float64       `json:"cpu_pct"`
	Final    *Final        `json:"final,omitempty"`
	Tally    wireTally     `json:"tally"`
}

func (t Tick) MarshalJSON() ([]byte, error) {
	return json.Marshal(wireTick{t.Second, t.At, t.Span, t.InFlight, t.CPU, t.Final, t.tally.wire()})
}

func (t *Tick) UnmarshalJSON(raw []byte) error {
	var w wireTick
	if err := json.Unmarshal(raw, &w); err != nil {
		return err
	}
	*t = Tick{w.Second, w.At, w.Span, w.InFlight, w.CPU, w.Final, w.Tally.tally()}
	return nil
}
