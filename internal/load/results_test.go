package load

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tu-hm/surge/internal/scenario"
)

func newTestStats(rules ...string) *Stats {
	s := &Stats{classes: map[string]int64{}, codes: map[int]int64{}, byRequest: map[string]*requestStats{},
		elapsed: time.Second, sending: time.Second}
	for _, rule := range rules {
		t, err := ParseThreshold(rule)
		if err != nil {
			panic(err)
		}
		s.cfg.Thresholds = append(s.cfg.Thresholds, t)
	}
	return s
}

func TestParseThresholdRejects(t *testing.T) {
	for _, in := range []string{"", "p95", "p95<", "p95<300", "p95<=300ms", "p95<-1s", "p0<1s", "p101<1s", "pNaN<1s",
		"95<1s", "avg<1s", "errors<", "errors<x", "errors<-1%", "errors<NaN", "errors<101%"} {
		if got, err := ParseThreshold(in); err == nil {
			t.Errorf("%q: got %+v, want an error", in, got)
		}
	}
}

func TestVerdicts(t *testing.T) {
	tests := []struct {
		rule string
		pass bool
	}{
		{"p95<300ms", true}, {"p95<0.3s", true}, {" p97 < 200ms ", true}, {"p99.9<90ms", false},
		{"errors<3%", true}, {"errors<3", true}, {"errors<2%", false}, {"errors<1.5%", false},
	}
	for _, tt := range tests {
		s := newTestStats(tt.rule)
		for range 98 {
			s.add(100*time.Millisecond, result{class: "ok", code: 200})
		}
		s.add(time.Millisecond, result{class: "5xx", code: 500})
		s.add(time.Hour, result{class: "timeout"})
		if got := s.Verdicts(); len(got) != 1 || got[0].Pass != tt.pass || s.Failed() == tt.pass {
			t.Errorf("%q: got %+v, want pass %v", tt.rule, got, tt.pass)
		}
	}
}

func TestLatencyThresholdFailsWhenNothingSucceeded(t *testing.T) {
	s := newTestStats("p95<1h")
	s.add(time.Microsecond, result{class: "conn_error"})
	if !s.Failed() || !strings.Contains(printed(s), "FAIL  p95<1h (actual n/a)") {
		t.Errorf("want a failure, got:\n%s", printed(s))
	}
}

func TestInterruptedRunHasNoVerdicts(t *testing.T) {
	s := newTestStats("p95<1ns")
	s.add(time.Second, result{class: "ok", code: 200})
	s.stopped = true
	if s.Failed() || len(s.Verdicts()) != 0 || !strings.Contains(printed(s), "not checked") {
		t.Errorf("want no verdict on a partial run, got:\n%s", printed(s))
	}
}

func TestScenarioRunWritesResults(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		switch {
		case r.Method == "GET" && r.URL.Path == "/good" && r.URL.Query().Get("q") == "a b":
		case r.Method == "POST" && r.URL.Path == "/bad" && string(body) == "a b":
			w.WriteHeader(503)
		default:
			t.Errorf("unexpected %s %s %q", r.Method, r.URL, body)
		}
	}))
	defer srv.Close()

	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "d.csv"), []byte("term\na b\n"), 0o644)
	path := filepath.Join(dir, "s.json")
	os.WriteFile(path, []byte(`{"data": "d.csv", "requests": [
		{"name": "good", "weight": 1, "url": "`+srv.URL+`/good?q={{term}}"},
		{"name": "bad", "weight": 1, "method": "POST", "url": "`+srv.URL+`/bad", "body": "{{term}}"}]}`), 0o644)

	cfg := openConfig("")
	var err error
	if cfg.Scenario, err = scenario.Load(path); err != nil {
		t.Fatal(err)
	}
	cfg.Thresholds = newTestStats("errors<1%").cfg.Thresholds
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	s := Run(context.Background(), cfg, nil)

	out := filepath.Join(dir, "results.json")
	if err := s.WriteJSON(out); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(out)
	var r results
	if err := json.Unmarshal(raw, &r); err != nil {
		t.Fatal(err)
	}
	good, bad := r.ByRequest["good"], r.ByRequest["bad"]
	if r.Requests != 100 || good.Requests+bad.Requests != 100 || good.Requests == 0 || bad.Requests == 0 {
		t.Errorf("requests %d, good %d, bad %d; want 100 split between both", r.Requests, good.Requests, bad.Requests)
	}
	if r.StatusCodes["200"] != good.Requests || r.StatusCodes["503"] != bad.Requests || r.Errors["5xx"] != bad.Errors {
		t.Errorf("status codes %v, errors %v don't match good %+v, bad %+v", r.StatusCodes, r.Errors, good, bad)
	}
	if good.P95MS == nil || bad.P95MS != nil {
		t.Errorf("good p95 %v, bad p95 %v; want a value and null", good.P95MS, bad.P95MS)
	}
	if !strings.Contains(string(raw), `"rule": "errors<1%"`) || len(r.Thresholds) != 1 || r.Thresholds[0].Pass {
		t.Errorf("want errors<1%% to fail, got:\n%s", raw)
	}
	if left, _ := filepath.Glob(filepath.Join(dir, ".results.json*")); len(left) > 0 {
		t.Errorf("temporary files left behind: %v", left)
	}
}

func TestCheckWritable(t *testing.T) {
	dir := t.TempDir()
	if CheckWritable(dir) == nil || CheckWritable(filepath.Join(dir, "missing", "r.json")) == nil {
		t.Error("want errors for a directory and for a missing folder")
	}
	if err := CheckWritable(filepath.Join(dir, "r.json")); err != nil {
		t.Error(err)
	}
	if left, _ := os.ReadDir(dir); len(left) != 0 {
		t.Errorf("left %d files behind", len(left))
	}
}
