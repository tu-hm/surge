package load

import (
	"fmt"
	"io"
	"sync"
	"time"
)

var errorClasses = []string{"timeout", "conn_error", "4xx", "5xx"}

type Stats struct {
	mu      sync.Mutex
	total   int64
	latSum  time.Duration
	classes map[string]int64
	elapsed time.Duration
}

func (s *Stats) add(lat time.Duration, class string) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.latSum += lat
	s.classes[class]++
	s.total++
}

func (s *Stats) Print(w io.Writer) {
	if s.total == 0 {
		fmt.Fprintln(w, "requests 0")
		return
	}
	var errs int64
	for _, c := range errorClasses {
		errs += s.classes[c]
	}

	fmt.Fprintf(w, "requests     %d in %s\n", s.total, s.elapsed.Round(time.Millisecond))
	fmt.Fprintf(w, "throughput   %.1f req/s\n", float64(s.total)/s.elapsed.Seconds())
	fmt.Fprintf(w, "avg latency  %s\n", (s.latSum / time.Duration(s.total)).Round(time.Microsecond))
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
}

func percent(n, total int64) float64 {
	return float64(n) / float64(total) * 100
}
