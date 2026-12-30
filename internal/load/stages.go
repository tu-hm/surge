package load

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
)

type Stage struct {
	Dur    time.Duration
	Target float64
}

func ParseStages(s string) ([]Stage, error) {
	var out []Stage
	for _, part := range strings.Split(s, ",") {
		durStr, targetStr, ok := strings.Cut(strings.TrimSpace(part), ":")
		if !ok {
			return nil, fmt.Errorf("stage %q: want DURATION:TARGET", part)
		}
		dur, err := time.ParseDuration(durStr)
		if err != nil {
			return nil, fmt.Errorf("stage %q: %w", part, err)
		}
		target, err := strconv.ParseFloat(targetStr, 64)
		if err != nil {
			return nil, fmt.Errorf("stage %q: %w", part, err)
		}
		if dur < 0 || !(target >= 0) || math.IsInf(target, 0) {
			return nil, fmt.Errorf("stage %q: duration and target can't be negative or infinite", part)
		}
		out = append(out, Stage{dur, target})
	}
	return out, nil
}

func TargetAt(stages []Stage, t time.Duration) float64 {
	from := 0.0
	for _, s := range stages {
		if t < s.Dur {
			return from + (s.Target-from)*float64(t)/float64(s.Dur)
		}
		t -= s.Dur
		from = s.Target
	}
	return from
}

func dueAt(stages []Stage, i int) (time.Duration, bool) {
	n, from := float64(i), 0.0
	var base time.Duration
	for _, s := range stages {
		secs := s.Dur.Seconds()
		area := (from + s.Target) / 2 * secs
		if n < area-1e-9 {
			if n <= 0 {
				return base, true
			}
			slope := (s.Target - from) / secs
			t := 2 * n / (from + math.Sqrt(max(0, from*from+2*slope*n)))
			return base + time.Duration(t*float64(time.Second)), true
		}
		n -= area
		base += s.Dur
		from = s.Target
	}
	return 0, false
}

func totalDur(stages []Stage) time.Duration {
	var d time.Duration
	for _, s := range stages {
		d += s.Dur
	}
	return d
}

func maxTarget(stages []Stage) float64 {
	top := 0.0
	for _, s := range stages {
		top = max(top, s.Target)
	}
	return top
}

func averageTarget(stages []Stage) float64 {
	area, from := 0.0, 0.0
	for _, s := range stages {
		area += (from + s.Target) / 2 * s.Dur.Seconds()
		from = s.Target
	}
	return area / totalDur(stages).Seconds()
}
