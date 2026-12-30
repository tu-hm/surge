package load

import (
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
	"time"
)

type Threshold struct {
	Rule       string
	percentile float64 // 0 means the rule is about errors
	latency    time.Duration
	errorPct   float64
}

// ParseThreshold reads "p95<300ms" (any percentile, any Go duration) or
// "errors<1%" (the % is optional).
func ParseThreshold(s string) (Threshold, error) {
	t := Threshold{Rule: strings.TrimSpace(s)}
	metric, limit, ok := strings.Cut(t.Rule, "<")
	if !ok {
		return t, fmt.Errorf("threshold %q: want METRIC<LIMIT, e.g. p95<300ms or errors<1%%", s)
	}
	metric, limit = strings.TrimSpace(metric), strings.TrimSpace(limit)

	if metric == "errors" {
		pct, err := strconv.ParseFloat(strings.TrimSuffix(limit, "%"), 64)
		if err != nil || !(pct > 0 && pct <= 100) {
			return t, fmt.Errorf("threshold %q: the limit must be a percentage above 0 and at most 100", s)
		}
		t.errorPct = pct
		return t, nil
	}

	p, err := strconv.ParseFloat(strings.TrimPrefix(metric, "p"), 64)
	if !strings.HasPrefix(metric, "p") || err != nil || !(p > 0 && p <= 100) {
		return t, fmt.Errorf("threshold %q: unknown metric %q, want errors or a percentile such as p95", s, metric)
	}
	d, err := time.ParseDuration(limit)
	if err != nil || d <= 0 {
		return t, fmt.Errorf("threshold %q: the limit must be a duration above 0, e.g. 300ms", s)
	}
	t.percentile, t.latency = p, d
	return t, nil
}

type Verdict struct {
	Rule   string `json:"rule"`
	Pass   bool   `json:"pass"`
	actual string
}

// Verdicts checks every threshold. An interrupted run gets none: a partial
// result proves nothing.
func (s *Stats) Verdicts() []Verdict {
	out := []Verdict{}
	if s.stopped {
		return out
	}
	for _, t := range s.cfg.Thresholds {
		v := Verdict{Rule: t.Rule, actual: "n/a"}
		switch {
		case t.percentile == 0 && s.total > 0:
			pct := percent(s.errorCount(), s.total)
			v.Pass, v.actual = pct < t.errorPct, formatPct(pct)
		case t.percentile > 0 && s.ok.Total() > 0:
			d := s.ok.Percentile(t.percentile)
			v.Pass, v.actual = d < t.latency, formatDur(d)
		}
		out = append(out, v)
	}
	return out
}

func (s *Stats) Failed() bool {
	for _, v := range s.Verdicts() {
		if !v.Pass {
			return true
		}
	}
	return false
}

func (s *Stats) printThresholds(w io.Writer) {
	if len(s.cfg.Thresholds) == 0 {
		return
	}
	fmt.Fprintln(w, "\nthresholds")
	if s.stopped {
		fmt.Fprintln(w, "  not checked: the run was interrupted")
		return
	}
	for _, v := range s.Verdicts() {
		word := "FAIL"
		if v.Pass {
			word = "PASS"
		}
		fmt.Fprintf(w, "  %s  %s (actual %s)\n", word, v.Rule, v.actual)
	}
}

func formatPct(pct float64) string {
	return strconv.FormatFloat(math.Round(pct*1000)/1000, 'f', -1, 64) + "%"
}
