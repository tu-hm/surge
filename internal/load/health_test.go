package load

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestHealthWarnings(t *testing.T) {
	s := newTestStats()
	s.add(time.Millisecond, result{class: "ok", code: 200})
	s.seconds = []Second{{CPU: 20}, {CPU: 79}}
	if out := printed(s); strings.Contains(out, "WARNING") || !strings.Contains(out, "79%") {
		t.Errorf("want the peak and no warning, got:\n%s", out)
	}
	s.seconds = append(s.seconds, Second{CPU: 81})
	s.noPorts, s.noFiles = 3, 4
	out := printed(s)
	for _, want := range []string{"above 80%", "3 connections failed because this machine ran out of local ports", "4 connections failed because of the open files"} {
		if !strings.Contains(out, want) {
			t.Errorf("want %q in:\n%s", want, out)
		}
	}
}

func TestConnectionsAreCounted(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Connection", "close")
		io.WriteString(w, "ok")
	}))
	defer srv.Close()
	cfg := openConfig(srv.URL)
	if s := Run(context.Background(), cfg, nil); s.conns != 100 || s.total != 100 {
		t.Errorf("%d connections for %d requests, want 100 for 100", s.conns, s.total)
	}
}

func TestCPUTimeAdvances(t *testing.T) {
	before := cpuTime()
	for t0 := time.Now(); time.Since(t0) < 100*time.Millisecond; {
	}
	if used := cpuTime() - before; used < 50*time.Millisecond {
		t.Errorf("spinning for 100ms used %s of CPU", used)
	}
}

func TestDialErrorsAreClassified(t *testing.T) {
	s := &Stats{}
	s.count(&netError{syscall.EADDRNOTAVAIL})
	s.count(&netError{syscall.EMFILE})
	s.count(&netError{syscall.ECONNREFUSED})
	if got, _ := s.collect(); got.noPorts != 1 || got.noFiles != 1 || got.conns != 0 {
		t.Errorf("got %d, %d, %d; want 1, 1, 0", got.noPorts, got.noFiles, got.conns)
	}
}

type netError struct{ err error }

func (e *netError) Error() string { return e.err.Error() }
func (e *netError) Unwrap() error { return e.err }
