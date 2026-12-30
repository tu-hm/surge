package dist

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tu-hm/surge/internal/load"
	"github.com/tu-hm/surge/internal/scenario"
)

func listen(t *testing.T) net.Listener {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	return ln
}

func target(t *testing.T, h http.HandlerFunc) (url string, count *atomic.Int64) {
	count = &atomic.Int64{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		count.Add(1)
		if h != nil {
			h(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv.URL, count
}

func openConfig(url string, d time.Duration) load.Config {
	return load.Config{URL: url, Method: "GET", Model: "open", Rate: 101, MaxInFlight: 100,
		Duration: d, Timeout: 5 * time.Second, Grace: time.Second}
}

type outcome struct {
	stats *load.Stats
	err   error
}

func startCoordinator(stop context.Context, c *Coordinator, ln net.Listener) <-chan outcome {
	if c.Log == nil {
		c.Log = io.Discard
	}
	out := make(chan outcome, 1)
	go func() {
		stats, err := c.Run(stop, ln)
		out <- outcome{stats, err}
	}()
	return out
}

func newAgent(t *testing.T, ln net.Listener) *Agent {
	return &Agent{Coordinator: "http://" + ln.Addr().String(), ResultsDir: t.TempDir(), GiveUpAfter: time.Second, Log: io.Discard}
}

func report(s *load.Stats) string {
	var b strings.Builder
	s.Print(&b)
	return b.String()
}

func results(t *testing.T, s *load.Stats) (r struct {
	Requests, Dropped int64
	Stopped           bool
	ByRequest         map[string]struct{ Requests int64 } `json:"by_request"`
	Series            []struct{ Requests int64 }
}) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "r.json")
	if err := s.WriteJSON(path); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(path)
	if err := json.Unmarshal(raw, &r); err != nil {
		t.Fatal(err)
	}
	return r
}

func TestAgentsTogetherApplyThePlanOnce(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	seen := map[string]int{}
	url, count := target(t, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen[r.URL.Path]++
		mu.Unlock()
	})
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "d.csv"), []byte("id\n1\n2\n3\n4\n5\n"), 0o644)
	path := filepath.Join(dir, "s.json")
	os.WriteFile(path, []byte(`{"data": "d.csv", "requests": [{"name": "a", "weight": 1, "url": "`+url+`/{{id}}"}]}`), 0o644)

	cfg := openConfig("", 2*time.Second)
	var err error
	if cfg.Scenario, err = scenario.Load(path); err != nil {
		t.Fatal(err)
	}
	ln := listen(t)
	var live strings.Builder
	out := startCoordinator(context.Background(), &Coordinator{Config: cfg, Agents: 3, StartDelay: 300 * time.Millisecond, Live: &live}, ln)
	var wg sync.WaitGroup
	for range 3 {
		wg.Go(func() {
			if err := newAgent(t, ln).Run(context.Background(), listen(t)); err != nil {
				t.Errorf("agent: %v", err)
			}
		})
	}
	wg.Wait()
	got := <-out
	if got.err != nil {
		t.Fatal(got.err)
	}
	r := results(t, got.stats)
	inSeries := int64(0)
	for _, sec := range r.Series {
		inSeries += sec.Requests
	}
	if r.Requests != 202 || count.Load() != 202 || r.ByRequest["a"].Requests != 202 || inSeries != 202 || r.Dropped != 0 || r.Stopped {
		t.Errorf("want exactly 202 requests everywhere, server saw %d, got %+v", count.Load(), r)
	}
	for id, n := range seen {
		if n < 38 || n > 43 {
			t.Errorf("data row %s used %d times, want about 40", id, n)
		}
	}
	if n := strings.Count(live.String(), "\n"); n < 1 || n > 2 {
		t.Errorf("want one merged live line per second, got:\n%s", live.String())
	}
}

func TestLateStartIsRefused(t *testing.T) {
	t.Parallel()
	url, count := target(t, nil)
	ln := listen(t)
	out := startCoordinator(context.Background(), &Coordinator{Config: openConfig(url, time.Second), Agents: 1, StartDelay: -10 * time.Millisecond}, ln)
	agentErr := make(chan error, 1)
	go func() { agentErr <- newAgent(t, ln).Run(context.Background(), listen(t)) }()
	if got := <-out; got.err == nil || !strings.Contains(got.err.Error(), "didn't start") {
		t.Errorf("coordinator: got %v, want a refused start", got.err)
	}
	if err := <-agentErr; err == nil || count.Load() != 0 {
		t.Errorf("agent: got %v after %d requests, want an error and none", err, count.Load())
	}
}

func TestWrongClockIsRefused(t *testing.T) {
	t.Parallel()
	ln := listen(t)
	stop, cancel := context.WithCancel(context.Background())
	out := startCoordinator(stop, &Coordinator{Config: openConfig("http://x", time.Second), Agents: 1}, ln)
	for _, skew := range []time.Duration{200 * time.Millisecond, -200 * time.Millisecond} {
		a := newAgent(t, ln)
		a.clockSkew = skew
		if err := a.Run(context.Background(), listen(t)); err == nil || !strings.Contains(err.Error(), "clock is off") {
			t.Errorf("skew %s: got %v, want a refusal", skew, err)
		}
	}
	cancel()
	if got := <-out; got.err != ErrStopped {
		t.Errorf("got %v, want ErrStopped", got.err)
	}
}

func deadAgent(t *testing.T, coordinator net.Listener) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /clock", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(clockMsg{"dead", time.Now()})
	})
	mux.HandleFunc("POST /start", func(w http.ResponseWriter, r *http.Request) {})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	msg := registerMsg{"dead", srv.Listener.Addr().String()}
	if err := call(context.Background(), control, "POST", "http://"+coordinator.Addr().String()+"/register", msg, nil); err != nil {
		t.Fatal(err)
	}
}

func TestLostAgentMakesTheResultIncomplete(t *testing.T) {
	t.Parallel()
	url, count := target(t, nil)
	ln := listen(t)
	out := startCoordinator(context.Background(), &Coordinator{Config: openConfig(url, time.Second), Agents: 2, StartDelay: 300 * time.Millisecond}, ln)
	deadAgent(t, ln)
	if err := newAgent(t, ln).Run(context.Background(), listen(t)); err != nil {
		t.Errorf("the healthy agent failed: %v", err)
	}
	got := <-out
	if got.err != nil {
		t.Fatal(got.err)
	}
	r := results(t, got.stats)
	if !got.stats.Stopped() || r.Requests != count.Load() || r.Requests < 50 || r.Requests > 51 {
		t.Errorf("stopped %v, %d requests, server saw %d; want a partial result with half the load", got.stats.Stopped(), r.Requests, count.Load())
	}
	if text := report(got.stats); !strings.Contains(text, "INCOMPLETE: lost agent") {
		t.Errorf("want the lost agent in the report, got:\n%s", text)
	}
}

func TestStoppingTheCoordinatorStopsTheAgents(t *testing.T) {
	t.Parallel()
	url, count := target(t, nil)
	ln := listen(t)
	stop, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()
	out := startCoordinator(stop, &Coordinator{Config: openConfig(url, time.Minute), Agents: 2, StartDelay: 300 * time.Millisecond}, ln)
	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() {
			if err := newAgent(t, ln).Run(context.Background(), listen(t)); err == nil {
				t.Error("agent: want an error after an early stop")
			}
		})
	}
	wg.Wait()
	got := <-out
	if got.err != nil {
		t.Fatal(got.err)
	}
	if r := results(t, got.stats); !r.Stopped || r.Requests != count.Load() || r.Requests == 0 {
		t.Errorf("got %+v, server saw %d", r, count.Load())
	}
	if text := report(got.stats); !strings.Contains(text, "INTERRUPTED") {
		t.Errorf("want INTERRUPTED, got:\n%s", text)
	}
}

func TestAgentKeepsItsResultsWhenTheCoordinatorIsGone(t *testing.T) {
	t.Parallel()
	url, count := target(t, nil)
	ln := listen(t)
	a := newAgent(t, ln)
	agentLn := listen(t)
	registered := make(chan string, 1)
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var msg registerMsg
		if r.URL.Path == "/register" && readJSON(w, r, &msg) {
			registered <- msg.Agent
		}
	})}
	go srv.Serve(ln)
	done := make(chan error, 1)
	go func() { done <- a.Run(context.Background(), agentLn) }()

	id := <-registered
	agentURL := "http://" + agentLn.Addr().String()
	msg := startMsg{Agent: "guess", StartAt: time.Now().Add(300 * time.Millisecond), Config: openConfig(url, time.Second)}
	if err := call(context.Background(), control, "POST", agentURL+"/start", msg, nil); err == nil {
		t.Error("a start without the agent's ID was accepted")
	}
	msg.Agent = id
	if err := call(context.Background(), control, "POST", agentURL+"/start", msg, nil); err != nil {
		t.Fatal(err)
	}
	srv.Close()

	if err := <-done; err == nil || !strings.Contains(err.Error(), "surge-agent-") {
		t.Errorf("got %v, want an error naming the local results file", err)
	}
	files, _ := filepath.Glob(filepath.Join(a.ResultsDir, "surge-agent-*.json"))
	if len(files) != 1 {
		t.Fatalf("got files %v, want one", files)
	}
	raw, _ := os.ReadFile(files[0])
	if want := []byte(`"requests": 101,`); !bytes.Contains(raw, want) || count.Load() != 101 {
		t.Errorf("server saw %d, want 101 there and in the file:\n%s", count.Load(), raw)
	}
}

func TestRepeatedTickCountsOnce(t *testing.T) {
	t.Parallel()
	url, _ := target(t, nil)
	var ticks []load.Tick
	load.RunFrom(context.Background(), openConfig(url, 200*time.Millisecond), time.Now(), func(t load.Tick) { ticks = append(ticks, t) })

	cfg := openConfig(url, 200*time.Millisecond)
	c := &Coordinator{Config: cfg, merger: load.NewMerger(cfg), changed: make(chan struct{}, 2),
		agents: []*agentState{{id: "a"}, {id: "gone", lost: true}}}
	post := func(agent string) int {
		raw, err := json.Marshal(tickMsg{agent, ticks[0]})
		if err != nil {
			t.Fatal(err)
		}
		w := httptest.NewRecorder()
		c.tick(w, httptest.NewRequest("POST", "/tick", bytes.NewReader(raw)))
		return w.Code
	}
	for _, tt := range []struct {
		agent string
		want  int
	}{{"a", 200}, {"a", 200}, {"gone", 410}, {"stranger", 404}} {
		if got := post(tt.agent); got != tt.want {
			t.Errorf("%s: HTTP %d, want %d", tt.agent, got, tt.want)
		}
	}
	if r := results(t, c.merger.Finish(nil)); r.Requests != 21 {
		t.Errorf("%d requests, want 21 counted once", r.Requests)
	}
}
