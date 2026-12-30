package load

import (
	"fmt"
	"io"
	"math"
	"sync"
	"time"

	"github.com/tu-hm/surge/internal/hist"
)

var errorClasses = []string{"timeout", "conn_error", "4xx", "5xx"}

var percentiles = []float64{50, 90, 95, 99, 99.9}

const maxStartLag = 100 * time.Millisecond

type Stats struct {
	cfg     Config
	mu      sync.Mutex
	total   int64
	ok      hist.Hist
	failed  hist.Hist
	classes map[string]int64
	elapsed time.Duration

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

func (s *Stats) add(lat time.Duration, class string) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.inFlight--
	s.classes[class]++
	s.total++
	switch class {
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

func (s *Stats) Stopped() bool { return s.stopped }

func (s *Stats) Print(w io.Writer) {
	if s.stopped {
		fmt.Fprintf(w, "INTERRUPTED after %s of %s: this is a partial result\n",
			s.sending.Round(time.Millisecond), s.cfg.Length())
	}
	if s.total == 0 {
		fmt.Fprintln(w, "requests 0")
		return
	}
	var errs int64
	for _, c := range errorClasses {
		errs += s.classes[c]
	}

	fmt.Fprintf(w, "requests     %d in %s\n", s.total, s.elapsed.Round(time.Millisecond))
	fmt.Fprintf(w, "throughput   %.1f req/s\n", float64(s.total-s.classes["interrupted"])/s.elapsed.Seconds())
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
