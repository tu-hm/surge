package load

import (
	"context"
	"io"
	"net/http"
	"sync"
	"time"
)

func Run(stop context.Context, cfg Config, live io.Writer) *Stats {
	return RunFrom(stop, cfg, time.Now(), func(t Tick) {
		if live != nil && t.Final == nil {
			sec := t.second()
			sec.Print(live)
		}
	})
}

func RunFrom(stop context.Context, cfg Config, start time.Time, emit func(Tick)) *Stats {
	s := &Stats{cfg: cfg}
	client := newClient(cfg)
	transport := client.Transport.(*http.Transport)
	transport.DialContext = s.dial
	transport.ForceAttemptHTTP2 = true
	defer client.CloseIdleConnections()

	reqCtx, cancelReqs := context.WithCancel(context.Background())
	defer cancelReqs()

	stopLive := startLive(s, start, emit)

	var wg sync.WaitGroup
	if cfg.Model == "open" {
		runOpen(stop, reqCtx, cfg, start, client, s, &wg)
	} else {
		runClosed(stop, reqCtx, cfg, start, client, s, &wg)
	}
	s.sending = cfg.Length()
	if stop.Err() != nil {
		s.sending = min(s.sending, time.Since(start))
	}

	s.stopped = drain(stop, &wg, cfg.Grace, cancelReqs)
	s.elapsed = time.Since(start)
	stopLive()
	return s
}

func drain(stop context.Context, wg *sync.WaitGroup, grace time.Duration, cancelReqs func()) bool {
	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()

	select {
	case <-done:
		return stop.Err() != nil
	case <-stop.Done():
	}
	select {
	case <-done:
	case <-time.After(grace):
		cancelReqs()
		<-done
	}
	return true
}

func sleep(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return ctx.Err() == nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return true
	case <-ctx.Done():
		return false
	}
}
