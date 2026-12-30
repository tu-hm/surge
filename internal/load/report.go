package load

import (
	"fmt"
	"io"
	"math"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/tu-hm/surge/internal/hist"
)

var errorClasses = []string{"timeout", "conn_error", "4xx", "5xx"}

var percentiles = []float64{50, 90, 95, 99, 99.9}

const maxStartLag = 100 * time.Millisecond

type result struct {
	name, class string
	code        int // 0 when there was no complete response
}

type requestStats struct {
	ok            hist.Hist
	total, errors int64
}

type Stats struct {
	cfg     Config
	mu      sync.Mutex
	total   int64
	ok      hist.Hist
	failed  hist.Hist
	classes map[string]int64
	codes   map[int]int64
	elapsed time.Duration

	byRequest map[string]*requestStats // only filled for a scenario

	dropped int64
	maxLag  time.Duration

	sending  time.Duration
	stopped  bool
	inFlight int64
	current  tally
	seconds  []Second
}

func (s *Stats) begin(lag time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.inFlight++
	s.maxLag = max(s.maxLag, lag)
}

func (s *Stats) drop() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.dropped++
	s.current.dropped++
}

func (s *Stats) add(lat time.Duration, res result) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.inFlight--
	s.classes[res.class]++
	s.total++
	if res.code != 0 {
		s.codes[res.code]++
	}
	if res.name != "" {
		s.request(res.name).add(lat, res.class)
	}
	switch res.class {
	case "interrupted":
		return
	case "ok", "3xx":
		s.ok.Record(lat)
		s.current.ok.Record(lat)
	default:
		s.failed.Record(lat)
		s.current.errors++
	}
	s.current.done++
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

func (s *Stats) request(name string) *requestStats {
	r := s.byRequest[name]
	if r == nil {
		r = &requestStats{}
		s.byRequest[name] = r
	}
	return r
}

func (s *Stats) requestNames() []string {
	if s.cfg.Scenario == nil {
		return nil
	}
	var names []string
	for _, r := range s.cfg.Scenario.Requests {
		names = append(names, r.Name)
	}
	return names
}

func (s *Stats) errorCount() int64 {
	var n int64
	for _, c := range errorClasses {
		n += s.classes[c]
	}
	return n
}

func (s *Stats) throughput() float64 {
	return float64(s.total-s.classes["interrupted"]) / s.elapsed.Seconds()
}

func (s *Stats) Stopped() bool { return s.stopped }

func (s *Stats) Print(w io.Writer) {
	if s.stopped {
		fmt.Fprintf(w, "INTERRUPTED after %s of %s: this is a partial result\n",
			s.sending.Round(time.Millisecond), s.cfg.Length())
	}
	if s.total == 0 {
		fmt.Fprintln(w, "requests 0")
		s.printThresholds(w)
		return
	}
	errs := s.errorCount()

	fmt.Fprintf(w, "requests     %d in %s\n", s.total, s.elapsed.Round(time.Millisecond))
	fmt.Fprintf(w, "throughput   %.1f req/s\n", s.throughput())
	if s.cfg.Model == "open" {
		s.printSchedule(w)
	}
	fmt.Fprintf(w, "ok           %d\n", s.classes["ok"])
	if n := s.classes["3xx"]; n > 0 {
		fmt.Fprintf(w, "3xx          %d (redirects are not followed)\n", n)
	}
	fmt.Fprintf(w, "errors       %d (%.2f%%)\n", errs, percent(errs, s.total))
	for _, c := range errorClasses {
		if n := s.classes[c]; n > 0 {
			fmt.Fprintf(w, "  %-10s %d (%.2f%%)\n", c, n, percent(n, s.total))
		}
	}

	if n := s.classes["interrupted"]; n > 0 {
		fmt.Fprintf(w, "interrupted  %d (still running after the %s grace period)\n", n, s.cfg.Grace)
	}

	fmt.Fprintln(w)
	lowSample := printLatency(w, "latency, successful requests", &s.ok)
	if s.failed.Total() > 0 {
		lowSample = printLatency(w, "latency, failed requests", &s.failed) || lowSample
	}
	if lowSample {
		fmt.Fprintln(w, "  * too few samples for this percentile to be reliable")
	}
	s.printByRequest(w)
	s.printThresholds(w)
}

func (s *Stats) printByRequest(w io.Writer) {
	names := s.requestNames()
	if len(names) == 0 {
		return
	}
	width := 0
	for _, name := range names {
		width = max(width, utf8.RuneCountInString(name))
	}
	fmt.Fprintln(w, "\nby request")
	for _, name := range names {
		r := s.request(name)
		p95 := "n/a"
		if r.ok.Total() > 0 {
			p95 = formatDur(r.ok.Percentile(95))
		}
		fmt.Fprintf(w, "  %-*s  %d (%.1f%%)  p95 %s  errors %d\n",
			width, name, r.total, percent(r.total, s.total), p95, r.errors)
	}
}

func (s *Stats) printSchedule(w io.Writer) {
	target := fmt.Sprintf(" (target %d)", s.cfg.Rate)
	if len(s.cfg.Stages) > 0 {
		target = fmt.Sprintf(" (stages average %.1f)", averageTarget(s.cfg.Stages))
		if s.stopped {
			target = ""
		}
	}
	fmt.Fprintf(w, "sent rate    %.1f req/s%s\n", float64(s.total)/s.sending.Seconds(), target)
	fmt.Fprintf(w, "dropped      %d\n", s.dropped)
	if s.dropped > 0 {
		fmt.Fprintf(w, "  WARNING: --max-in-flight %d was full, so the target rate was not applied\n", s.cfg.MaxInFlight)
	}
	fmt.Fprintf(w, "start lag    %s max\n", formatDur(s.maxLag))
	if s.maxLag > maxStartLag {
		fmt.Fprintln(w, "  WARNING: surge fell behind its schedule; latencies include its own delay")
	}
}

func printLatency(w io.Writer, title string, h *hist.Hist) (lowSample bool) {
	fmt.Fprintf(w, "%s (n=%d)\n", title, h.Total())
	if h.Total() == 0 {
		fmt.Fprintln(w, "  n/a")
		return false
	}
	for _, p := range percentiles {
		mark := ""
		if h.Total() < int64(math.Round(10/(1-p/100))) {
			mark, lowSample = "*", true
		}
		fmt.Fprintf(w, "  %-10s %s%s\n", fmt.Sprintf("p%g", p), formatDur(h.Percentile(p)), mark)
	}
	fmt.Fprintf(w, "  %-10s %s\n", "max", formatDur(h.Max()))
	return lowSample
}

func formatDur(d time.Duration) string {
	unit := time.Duration(1)
	for d/unit >= 1000 {
		unit *= 10
	}
	return d.Round(unit).String()
}

func percent(n, total int64) float64 {
	return float64(n) / float64(total) * 100
}
