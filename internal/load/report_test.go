package load

import (
	"strings"
	"testing"
	"time"
)

func printed(s *Stats) string {
	var b strings.Builder
	s.Print(&b)
	return b.String()
}

func TestFailuresStayOutOfSuccessLatency(t *testing.T) {
	s := &Stats{classes: map[string]int64{}, elapsed: time.Second}
	for range 100 {
		s.add(50*time.Millisecond, result{class: "ok"})
		s.add(20*time.Microsecond, result{class: "conn_error"})
	}
	if got := s.ok.Percentile(50); got < 49*time.Millisecond || got > 51*time.Millisecond {
		t.Errorf("success p50 %v, want about 50ms", got)
	}
	if s.ok.Total() != 100 || s.failed.Total() != 100 {
		t.Errorf("ok %d, failed %d; want 100 each", s.ok.Total(), s.failed.Total())
	}
}

func TestPrintNoSuccesses(t *testing.T) {
	s := &Stats{classes: map[string]int64{}, elapsed: time.Second}
	s.add(time.Millisecond, result{class: "conn_error"})
	if out := printed(s); !strings.Contains(out, "successful requests (n=0)\n  n/a\n") {
		t.Errorf("want n/a for successes, got:\n%s", out)
	}
}

func TestPrintMarksLowSamplePercentiles(t *testing.T) {
	s := &Stats{classes: map[string]int64{}, elapsed: time.Second}
	for range 9_999 {
		s.add(5*time.Millisecond, result{class: "ok"})
	}
	if out := printed(s); strings.Count(out, "ms*") != 1 || !strings.Contains(out, "p99.9      4.98ms*") {
		t.Errorf("9,999 samples: want only p99.9 marked, got:\n%s", out)
	}
	s.add(5*time.Millisecond, result{class: "ok"})
	if out := printed(s); strings.Contains(out, "*") {
		t.Errorf("10,000 samples: want nothing marked, got:\n%s", out)
	}
}

func TestFormatDur(t *testing.T) {
	for d, want := range map[time.Duration]string{
		123_456 * time.Nanosecond:   "123µs",
		5_023_456 * time.Nanosecond: "5.02ms",
		999_960 * time.Nanosecond:   "1ms",
		1_234 * time.Millisecond:    "1.23s",
	} {
		if got := formatDur(d); got != want {
			t.Errorf("%v: got %s, want %s", d, got, want)
		}
	}
}
