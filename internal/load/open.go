package load

import (
	"context"
	"net/http"
	"sync"
	"time"
)

func runOpen(stop, reqCtx context.Context, cfg Config, client *http.Client, s *Stats, wg *sync.WaitGroup) {
	stages := cfg.plan()
	slots := make(chan struct{}, cfg.MaxInFlight)
	start := time.Now()

	for i := 0; ; i++ {
		offset, ok := dueAt(stages, i)
		if !ok {
			return
		}
		intended := start.Add(offset)
		if !sleep(stop, time.Until(intended)) {
			return
		}

		select {
		case slots <- struct{}{}:
		default:
			s.drop()
			continue
		}

		s.begin(time.Since(intended))
		wg.Add(1)
		go func() {
			defer wg.Done()
			res := doOne(reqCtx, client, cfg.nextCall())
			s.add(time.Since(intended), res)
			<-slots
		}()
	}
}
