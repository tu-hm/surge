package load

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func openConfig(url string) Config {
	cfg := testConfig(url)
	cfg.Model, cfg.Rate, cfg.MaxInFlight = "open", 200, 200
	cfg.Duration = 500 * time.Millisecond
	return cfg
}

func slowServer(t *testing.T, delay time.Duration) string {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(delay)
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func TestRunOpenKeepsScheduleWhenServerIsSlow(t *testing.T) {
	s := Run(context.Background(), openConfig(slowServer(t, 200*time.Millisecond)), nil)
	if s.total != 100 || s.classes["ok"] != 100 || s.dropped != 0 {
		t.Errorf("total %d, ok %d, dropped %d; want 100, 100, 0", s.total, s.classes["ok"], s.dropped)
	}
}

func TestRunOpenDropsWhenFull(t *testing.T) {
	cfg := openConfig(slowServer(t, 300*time.Millisecond))
	cfg.MaxInFlight = 10
	s := Run(context.Background(), cfg, nil)
	if s.dropped == 0 || s.total+s.dropped != 100 {
		t.Errorf("total %d + dropped %d; want 100 scheduled, some dropped", s.total, s.dropped)
	}
	if out := printed(s); !strings.Contains(out, "WARNING: --max-in-flight 10 was full") {
		t.Errorf("want a dropped warning, got:\n%s", out)
	}
}

func TestFreezeShowsInOpenModelOnly(t *testing.T) {
	frozen := func() string {
		from := time.Now().Add(300 * time.Millisecond)
		until := from.Add(300 * time.Millisecond)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if time.Now().After(from) {
				time.Sleep(time.Until(until))
			}
		}))
		t.Cleanup(srv.Close)
		return srv.URL
	}

	cfg := testConfig(frozen())
	cfg.Duration, cfg.Think = time.Second, 10*time.Millisecond
	closed := Run(context.Background(), cfg, nil).ok.Percentile(95)

	cfg = openConfig(frozen())
	cfg.Duration = time.Second
	open := Run(context.Background(), cfg, nil).ok.Percentile(95)

	if closed > 100*time.Millisecond || open < 150*time.Millisecond {
		t.Errorf("closed p95 %v, open p95 %v; want the stall only in the open one", closed, open)
	}
}
