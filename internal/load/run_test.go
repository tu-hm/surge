package load

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestClosedStagesAddAndRemoveUsers(t *testing.T) {
	var now, peak atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := now.Add(1)
		defer now.Add(-1)
		for p := peak.Load(); n > p && !peak.CompareAndSwap(p, n); p = peak.Load() {
		}
		time.Sleep(20 * time.Millisecond)
	}))
	defer srv.Close()

	cfg := testConfig(srv.URL)
	cfg.VUs = 0
	cfg.Stages = []Stage{{500 * time.Millisecond, 10}, {300 * time.Millisecond, 10}, {0, 2}, {700 * time.Millisecond, 2}}
	time.AfterFunc(1100*time.Millisecond, func() { peak.Store(0) })
	var high atomic.Int64
	time.AfterFunc(780*time.Millisecond, func() { high.Store(peak.Load()) })

	s := Run(context.Background(), cfg, nil)
	if high.Load() != 10 || peak.Load() != 2 {
		t.Errorf("peak %d users in the hold, %d after the drop; want 10, 2", high.Load(), peak.Load())
	}
	if s.classes["ok"] != s.total || s.seconds[len(s.seconds)-1].InFlight != 0 {
		t.Errorf("total %d, ok %d, in flight %d; removed users must finish their request", s.total, s.classes["ok"], s.seconds[len(s.seconds)-1].InFlight)
	}
}

func TestStopLetsRequestsFinishWithinGrace(t *testing.T) {
	for _, model := range []string{"open", "closed"} {
		cfg := openConfig(slowServer(t, 200*time.Millisecond))
		cfg.Model, cfg.Duration, cfg.Grace = model, time.Minute, 5*time.Second
		stop, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
		s := Run(stop, cfg, nil)
		cancel()
		if !s.Stopped() || s.total == 0 || s.classes["ok"] != s.total || s.elapsed > 2*time.Second {
			t.Errorf("%s: stopped %v, total %d, ok %d in %v", model, s.Stopped(), s.total, s.classes["ok"], s.elapsed)
		}
	}
}

func TestStopCancelsAfterGrace(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(10 * time.Second):
		}
	}))
	defer srv.Close()

	cfg := testConfig(srv.URL)
	cfg.Duration, cfg.Timeout, cfg.Grace = time.Minute, time.Minute, 200*time.Millisecond
	stop, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	s := Run(stop, cfg, nil)
	if s.classes["interrupted"] != 5 || s.failed.Total() != 0 || s.elapsed > 2*time.Second {
		t.Errorf("interrupted %d, failed %d in %v; want 5, 0", s.classes["interrupted"], s.failed.Total(), s.elapsed)
	}
	if out := printed(s); !strings.Contains(out, "INTERRUPTED") || !strings.Contains(out, "interrupted  5 ") {
		t.Errorf("want the interruption in the report, got:\n%s", out)
	}
}

func TestSecondsAddUpToTheTotals(t *testing.T) {
	cfg := openConfig(slowServer(t, 100*time.Millisecond))
	cfg.Duration, cfg.MaxInFlight = 1500*time.Millisecond, 10
	var live strings.Builder
	s := Run(context.Background(), cfg, &live)
	var done, dropped int64
	for _, sec := range s.seconds {
		done += sec.Done
		dropped += sec.Dropped
	}
	if len(s.seconds) != 2 || done != s.total || dropped != s.dropped || dropped == 0 {
		t.Errorf("%d seconds with %d done, %d dropped; totals %d, %d", len(s.seconds), done, dropped, s.total, s.dropped)
	}
	if n := strings.Count(live.String(), "\n"); n != 1 {
		t.Errorf("printed %d live lines, want 1:\n%s", n, live.String())
	}
}
