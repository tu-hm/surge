package load

import (
	"fmt"
	"io"
	"time"

	"github.com/tu-hm/surge/internal/hist"
)

type tally struct {
	ok                    hist.Hist
	done, errors, dropped int64
}

type Second struct {
	At       time.Duration
	Span     time.Duration
	Done     int64
	OK       int64
	P95      time.Duration
	Errors   int64
	Dropped  int64
	InFlight int64
}

func (s *Stats) takeSecond(at time.Duration) Second {
	s.mu.Lock()
	cur, inFlight := s.current, s.inFlight
	s.current = tally{}
	s.mu.Unlock()

	sec := Second{
		At: at, Span: at, Done: cur.done,
		OK: cur.ok.Total(), P95: cur.ok.Percentile(95),
		Errors: cur.errors, Dropped: cur.dropped, InFlight: inFlight,
	}
	if n := len(s.seconds); n > 0 {
		sec.Span = at - s.seconds[n-1].At
	}
	s.seconds = append(s.seconds, sec)
	return sec
}

func startLive(s *Stats, start time.Time, w io.Writer) (stop func()) {
	quit, finished := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(finished)
		tick := time.NewTicker(time.Second)
		defer tick.Stop()
		for {
			select {
			case <-quit:
				s.takeSecond(time.Since(start))
				return
			case <-tick.C:
				sec := s.takeSecond(time.Since(start))
				if w != nil {
					sec.print(w)
				}
			}
		}
	}()
	return func() {
		close(quit)
		<-finished
	}
}

func (sec Second) print(w io.Writer) {
	p95 := "n/a"
	if sec.OK > 0 {
		p95 = formatDur(sec.P95)
	}
	fmt.Fprintf(w, "%4.0fs  %7.1f req/s  in-flight %-5d p95 %-7s errors %-5d dropped %d\n",
		sec.At.Seconds(), float64(sec.Done)/sec.Span.Seconds(), sec.InFlight, p95, sec.Errors, sec.Dropped)
}
