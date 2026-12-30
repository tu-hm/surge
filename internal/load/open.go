package load

import (
	"context"
	"net/http"
	"sync"
	"time"
)

func runOpen(stop, reqCtx context.Context, cfg Config, start time.Time, client *http.Client, s *Stats, wg *sync.WaitGroup) {
	stages := cfg.plan()
	jobs := make(chan time.Time)
	defer close(jobs)
	workers := 0

	for i := cfg.Part; ; i += cfg.parts() {
		offset, ok := dueAt(stages, i)
		if !ok {
			return
		}
		intended := start.Add(offset)
		if !sleep(stop, time.Until(intended)) {
			return
		}

		select {
		case jobs <- intended:
			continue
		default:
		}
		if workers == cfg.MaxInFlight {
			s.recorder(0).drop()
			continue
		}
		rec := s.recorder(workers)
		workers++
		wg.Add(1)
		go func() {
			defer wg.Done()
			send := func(intended time.Time) {
				rec.begin(time.Since(intended))
				res := doOne(reqCtx, client, cfg.nextCall())
				rec.end(time.Since(intended), res)
			}
			send(intended)
			for intended := range jobs {
				send(intended)
			}
		}()
	}
}
