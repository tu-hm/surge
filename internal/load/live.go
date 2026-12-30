package load

import (
	"fmt"
	"io"
	"math"
	"time"
)

type Second struct {
	At       time.Duration
	Span     time.Duration
	Done     int64
	OK       int64
	P95      time.Duration
	Errors   int64
	Dropped  int64
	InFlight int64
	CPU      float64
}

func (t *Tick) second() Second {
	return Second{
		At: t.At, Span: t.Span, Done: t.tally.done(),
		OK: t.tally.ok.Total(), P95: t.tally.ok.Percentile(95),
		Errors: t.tally.errorCount(), Dropped: t.tally.dropped, InFlight: t.InFlight, CPU: t.CPU,
	}
}

func startLive(s *Stats, start time.Time, emit func(Tick)) (stop func()) {
	quit, finished := make(chan struct{}), make(chan struct{})
	last, lastCPU := Tick{}, cpuTime()
	take := func(at time.Duration) Tick {
		cpu := cpuTime()
		t := Tick{Second: max(last.Second+1, int(math.Round(at.Seconds()))), At: at, Span: at - last.At}
		if t.Span >= minCPUSpan {
			t.CPU = cpuPercent(cpu-lastCPU, t.Span)
		}
		t.tally, t.InFlight = s.collect()
		s.merge(t.tally)
		s.seconds = append(s.seconds, t.second())
		last, lastCPU = t, cpu
		return t
	}
	go func() {
		defer close(finished)
		tick := time.NewTicker(time.Second)
		defer tick.Stop()
		for {
			select {
			case <-quit:
				t := take(time.Since(start))
				t.Final = &Final{Sending: s.sending, Elapsed: s.elapsed, Stopped: s.stopped}
				emit(t)
				return
			case <-tick.C:
				emit(take(time.Since(start)))
			}
		}
	}()
	return func() {
		close(quit)
		<-finished
	}
}

func (sec Second) Print(w io.Writer) {
	p95 := "n/a"
	if sec.OK > 0 {
		p95 = formatDur(sec.P95)
	}
	fmt.Fprintf(w, "%4.0fs  %7.1f req/s  in-flight %-5d p95 %-7s errors %-5d dropped %d\n",
		sec.At.Seconds(), float64(sec.Done)/sec.Span.Seconds(), sec.InFlight, p95, sec.Errors, sec.Dropped)
}
