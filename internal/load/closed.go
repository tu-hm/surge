package load

import (
	"context"
	"errors"
	"io"
	"math"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

func newClient(cfg Config) *http.Client {
	conns := int(math.Ceil(maxTarget(cfg.plan()))) * 2
	if cfg.Model == "open" {
		conns = cfg.MaxInFlight
	}
	return &http.Client{
		Timeout: cfg.Timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
		Transport: &http.Transport{
			MaxIdleConns:        conns,
			MaxIdleConnsPerHost: conns,
		},
	}
}

func doOne(ctx context.Context, client *http.Client, cfg Config) string {
	req, err := http.NewRequestWithContext(ctx, cfg.Method, cfg.URL, strings.NewReader(cfg.Body))
	if err != nil {
		return "conn_error"
	}

	if cfg.Headers != nil {
		req.Header = cfg.Headers.Clone()
	}
	if host := cfg.Headers.Get("Host"); host != "" {
		req.Host = host
	}

	resp, err := client.Do(req)
	if err == nil {
		_, err = io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
	}

	return classify(resp, err)
}

func classify(resp *http.Response, err error) string {
	switch {
	case err == nil && resp.StatusCode >= 500:
		return "5xx"
	case err == nil && resp.StatusCode >= 400:
		return "4xx"
	case err == nil && resp.StatusCode >= 300:
		return "3xx"
	case err == nil:
		return "ok"
	case errors.Is(err, context.Canceled):
		return "interrupted"
	}
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return "timeout"
	}
	return "conn_error"
}

const adjustEvery = 100 * time.Millisecond

func runClosed(stop, reqCtx context.Context, cfg Config, client *http.Client, s *Stats, wg *sync.WaitGroup) {
	stages := cfg.plan()
	start := time.Now()
	run, cancel := context.WithDeadline(stop, start.Add(cfg.Length()))
	defer cancel()

	tick := time.NewTicker(adjustEvery)
	defer tick.Stop()

	var users []context.CancelFunc
	for {
		want := int(math.Round(TargetAt(stages, time.Since(start))))
		for len(users) < want {
			ctx, remove := context.WithCancel(run)
			users = append(users, remove)
			wg.Add(1)
			go func() {
				defer wg.Done()
				runUser(ctx, reqCtx, cfg, client, s)
			}()
		}
		for len(users) > want {
			users[len(users)-1]()
			users = users[:len(users)-1]
		}

		select {
		case <-run.Done():
			return
		case <-tick.C:
		}
	}
}

func runUser(ctx, reqCtx context.Context, cfg Config, client *http.Client, s *Stats) {
	for ctx.Err() == nil {
		s.begin(0)
		t0 := time.Now()
		class := doOne(reqCtx, client, cfg)
		s.add(time.Since(t0), class)
		if !sleep(ctx, cfg.Think) {
			return
		}
	}
}
