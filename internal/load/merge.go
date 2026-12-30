package load

import "slices"

type Merger struct {
	stats  *Stats
	open   map[int]*Tick
	closed int
}

func NewMerger(cfg Config) *Merger {
	return &Merger{stats: &Stats{cfg: cfg}, open: map[int]*Tick{}}
}

func (m *Merger) Add(t Tick) {
	s := m.stats
	s.merge(t.tally)
	if f := t.Final; f != nil {
		s.elapsed, s.sending = max(s.elapsed, f.Elapsed), max(s.sending, f.Sending)
		s.stopped = s.stopped || f.Stopped
	} else {
		s.elapsed = max(s.elapsed, t.At)
		s.sending = max(s.sending, min(t.At, s.cfg.Length()))
	}

	n := max(t.Second, m.closed+1)
	sum := m.open[n]
	if sum == nil {
		sum = &Tick{Second: n, tally: &tally{}}
		m.open[n] = sum
	}
	sum.tally.merge(t.tally)
	sum.At, sum.Span = max(sum.At, t.At), max(sum.Span, t.Span)
	sum.InFlight += t.InFlight
	sum.CPU = max(sum.CPU, t.CPU)
}

func (m *Merger) Close(n int) []Second {
	var ready []int
	for sec := range m.open {
		if sec <= n {
			ready = append(ready, sec)
		}
	}
	slices.Sort(ready)
	var out []Second
	for _, sec := range ready {
		out = append(out, m.open[sec].second())
		delete(m.open, sec)
	}
	m.closed = max(m.closed, n)
	m.stats.seconds = append(m.stats.seconds, out...)
	return out
}

func (m *Merger) Finish(problems []string) *Stats {
	s := m.stats
	s.problems = problems
	s.stopped = s.stopped || len(problems) > 0
	return s
}
