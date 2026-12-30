package load

import (
	"sync"
	"time"
)

func RunOpen(cfg Config) *Stats {
	s := &Stats{
		cfg:     cfg,
		classes: map[string]int64{},
	}

	client := newClient(cfg)
	defer client.CloseIdleConnections()

	slots := make(chan struct{}, cfg.MaxInFlight)
	var wg sync.WaitGroup
	start := time.Now()

	for i := 0; ; i++ {
		offset := time.Duration(float64(i) * float64(time.Second) / float64(cfg.Rate))
		if offset >= cfg.Duration {
			break
		}

		intended := start.Add(offset)
		time.Sleep(time.Until(intended))

		select {
		case slots <- struct{}{}:
		default:
			s.dropped++
			continue
		}

		s.maxLag = max(s.maxLag, time.Since(intended))
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, class := doOne(client, cfg)
			s.add(time.Since(intended), class)
			<-slots
		}()
	}

	wg.Wait()
	s.elapsed = time.Since(start)
	return s
}
