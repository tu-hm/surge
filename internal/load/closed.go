package load

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

func newClient(cfg Config) *http.Client {
	conns := cfg.VUs * 2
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

func doOne(client *http.Client, cfg Config) (time.Duration, string) {
	req, err := http.NewRequest(cfg.Method, cfg.URL, strings.NewReader(cfg.Body))
	if err != nil {
		return 0, "conn_error"
	}

	if cfg.Headers != nil {
		req.Header = cfg.Headers.Clone()
	}
	if host := cfg.Headers.Get("Host"); host != "" {
		req.Host = host
	}

	t0 := time.Now()
	resp, err := client.Do(req)
	if err == nil {
		_, err = io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
	}

	return time.Since(t0), classify(resp, err)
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

func RunClosed(cfg Config) *Stats {
	s := &Stats{cfg: cfg, classes: map[string]int64{}}
	client := newClient(cfg)
	defer client.CloseIdleConnections()

	start := time.Now()
	deadline := start.Add(cfg.Duration)

	var wg sync.WaitGroup
	for range cfg.VUs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for time.Now().Before(deadline) {
				lat, class := doOne(client, cfg)
				s.add(lat, class)
				if time.Until(deadline) <= cfg.Think {
					return
				}
				time.Sleep(cfg.Think)
			}
		}()
	}

	wg.Wait()
	s.elapsed = time.Since(start)
	return s
}
