package load

import (
	"context"
	"io"
	"sync"
	"time"
)

func Run(stop context.Context, cfg Config, live io.Writer) *Stats {
	s := &Stats{cfg: cfg, classes: map[string]int64{}, codes: map[int]int64{}, byRequest: map[string]*requestStats{}}
	client := newClient(cfg)
	defer client.CloseIdleConnections()

	reqCtx, cancelReqs := context.WithCancel(context.Background())
	defer cancelReqs()

	start := time.Now()
	stopLive := startLive(s, start, live)

	var wg sync.WaitGroup
	if cfg.Model == "open" {
		runOpen(stop, reqCtx, cfg, client, s, &wg)
	} else {
		runClosed(stop, reqCtx, cfg, client, s, &wg)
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
