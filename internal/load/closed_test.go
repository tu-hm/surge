package load

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func testConfig(url string) Config {
	return Config{
		URL: url, Method: "GET", Model: "closed",
		VUs: 5, Duration: 200 * time.Millisecond, Timeout: 5 * time.Second,
	}
}

func TestRunClosedCountsEveryRequest(t *testing.T) {
	var got, conns atomic.Int64
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got.Add(1)
		time.Sleep(15 * time.Millisecond)
		io.WriteString(w, "ok")
	}))
	srv.Config.ConnState = func(_ net.Conn, st http.ConnState) {
		if st == http.StateNew {
			conns.Add(1)
		}
	}
	srv.Start()
	defer srv.Close()

	s := Run(context.Background(), testConfig(srv.URL), nil)
	if s.total == 0 || s.total != got.Load() || s.classes["ok"] != s.total {
		t.Errorf("total %d, ok %d, server saw %d", s.total, s.classes["ok"], got.Load())
	}
	if conns.Load() > 5 {
		t.Errorf("opened %d connections for 5 users", conns.Load())
	}
}

func TestDoOneSendsRequest(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if r.Method != "POST" || string(body) != "hi" || r.Header.Get("X-Id") != "1" || r.Host != "example.test" {
			t.Errorf("got %s %q X-Id=%q Host=%q", r.Method, body, r.Header.Get("X-Id"), r.Host)
		}
	}))
	defer srv.Close()

	cfg := testConfig(srv.URL)
	cfg.Method, cfg.Body = "POST", "hi"
	cfg.Headers = http.Header{"X-Id": {"1"}, "Host": {"example.test"}}
	client := newClient(cfg)
	for range 2 {
		if class := doOne(context.Background(), client, cfg.nextCall()).class; class != "ok" {
			t.Errorf("class %q, want ok", class)
		}
	}
}

func TestDoOneClasses(t *testing.T) {
	status := func(code int) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Location", "/elsewhere")
			w.WriteHeader(code)
		}
	}
	tests := []struct {
		want    string
		handler http.HandlerFunc
	}{
		{"ok", status(200)},
		{"3xx", status(302)},
		{"4xx", status(429)},
		{"5xx", status(503)},
		{"timeout", func(w http.ResponseWriter, r *http.Request) { time.Sleep(200 * time.Millisecond) }},
		{"timeout", func(w http.ResponseWriter, r *http.Request) {
			w.(http.Flusher).Flush()
			time.Sleep(200 * time.Millisecond)
		}},
	}
	for _, tt := range tests {
		srv := httptest.NewServer(tt.handler)
		cfg := testConfig(srv.URL)
		cfg.Timeout = 100 * time.Millisecond
		if got := doOne(context.Background(), newClient(cfg), cfg.nextCall()).class; got != tt.want {
			t.Errorf("got %q, want %q", got, tt.want)
		}
		srv.Close()
	}

	srv := httptest.NewServer(status(200))
	srv.Close()
	cfg := testConfig(srv.URL)
	if got := doOne(context.Background(), newClient(cfg), cfg.nextCall()).class; got != "conn_error" {
		t.Errorf("got %q, want conn_error", got)
	}
}
