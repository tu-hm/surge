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

	"github.com/tu-hm/surge/internal/scenario"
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

func doOne(ctx context.Context, client *http.Client, call scenario.Call) result {
	req, err := http.NewRequestWithContext(ctx, call.Method, call.URL, strings.NewReader(call.Body))
	if err != nil {
		return result{name: call.Name, class: "conn_error"}
	}

	if call.Header != nil {
		req.Header = call.Header
	}
	if host := call.Header.Get("Host"); host != "" {
		req.Host = host
	}

	resp, err := client.Do(req)
	if err == nil {
		_, err = io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
	}

	res := result{name: call.Name, class: classify(resp, err)}
	if err == nil {
		res.code = resp.StatusCode
	}
	return res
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

func runClosed(stop, reqCtx context.Context, cfg Config, start time.Time, client *http.Client, s *Stats, wg *sync.WaitGroup) {
	stages := cfg.plan()
	run, cancel := context.WithDeadline(stop, start.Add(cfg.Length()))
	defer cancel()

	tick := time.NewTicker(adjustEvery)
	defer tick.Stop()

	var users []context.CancelFunc
	for {
		want := cfg.share(int(math.Round(TargetAt(stages, time.Since(start)))))
		for len(users) < want {
			ctx, remove := context.WithCancel(run)
			rec := s.recorder(len(users))
			users = append(users, remove)
			wg.Add(1)
			go func() {
				defer wg.Done()
				runUser(ctx, reqCtx, cfg, client, rec)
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

func runUser(ctx, reqCtx context.Context, cfg Config, client *http.Client, rec *recorder) {
	for ctx.Err() == nil {
		call := cfg.nextCall()
		rec.begin(0)
		t0 := time.Now()
		res := doOne(reqCtx, client, call)
		rec.end(time.Since(t0), res)
		if !sleep(ctx, cfg.Think) {
			return
		}
	}
}
