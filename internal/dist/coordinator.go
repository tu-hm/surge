package dist

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/tu-hm/surge/internal/load"
)

const (
	lostAfter = 3500 * time.Millisecond

	maxClockOffset = 50 * time.Millisecond
)

var ErrStopped = errors.New("stopped before the test began")

type Coordinator struct {
	Config     load.Config
	Agents     int
	StartDelay time.Duration
	Live, Log  io.Writer

	mu      sync.Mutex
	agents  []*agentState
	ready   chan struct{}
	changed chan struct{}
	merger  *load.Merger
}

type agentState struct {
	id, addr string
	last     int
	lastAt   time.Duration
	seen     time.Time
	done     bool
	lost     bool
	stopped  bool
}

func (a *agentState) url(path string) string { return "http://" + a.addr + path }

var control = &http.Client{Timeout: 2 * time.Second}

func (c *Coordinator) Run(stop context.Context, ln net.Listener) (*load.Stats, error) {
	c.Config.Part, c.Config.Parts = 0, c.Agents
	c.ready, c.changed = make(chan struct{}), make(chan struct{}, c.Agents)
	c.merger = load.NewMerger(c.Config)

	mux := http.NewServeMux()
	mux.HandleFunc("POST /register", c.register)
	mux.HandleFunc("POST /tick", c.tick)
	srv := &http.Server{Handler: mux}
	go srv.Serve(ln)
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		srv.Shutdown(ctx)
	}()

	fmt.Fprintf(c.Log, "waiting for %d agents on %s\n", c.Agents, ln.Addr())
	select {
	case <-stop.Done():
		return nil, ErrStopped
	case <-c.ready:
	}
	if err := c.start(stop); err != nil {
		c.stopAgents()
		return nil, err
	}
	byUs := c.wait(stop)

	c.mu.Lock()
	defer c.mu.Unlock()
	c.closeSeconds()
	var problems []string
	for _, a := range c.agents {
		switch {
		case a.lost:
			problems = append(problems, fmt.Sprintf("lost agent %s after %s; what it sent later is missing",
				a.addr, a.lastAt.Round(time.Second)))
		case a.stopped && !byUs:
			problems = append(problems, fmt.Sprintf("agent %s was stopped after %s", a.addr, a.lastAt.Round(time.Second)))
		}
	}
	return c.merger.Finish(problems), nil
}

func (c *Coordinator) register(w http.ResponseWriter, r *http.Request) {
	var msg registerMsg
	if !readJSON(w, r, &msg) {
		return
	}
	host, port, err := net.SplitHostPort(msg.Addr)
	if err != nil || msg.Agent == "" {
		http.Error(w, "want an agent ID and an address", http.StatusBadRequest)
		return
	}
	if ip := net.ParseIP(host); host == "" || (ip != nil && ip.IsUnspecified()) {
		host, _, _ = net.SplitHostPort(r.RemoteAddr)
	}
	a := &agentState{id: msg.Agent, addr: net.JoinHostPort(host, port)}

	offset, err := clockOffset(r.Context(), a)
	if err != nil {
		http.Error(w, fmt.Sprintf("the coordinator can't reach you at %s: %v", a.addr, err), http.StatusBadRequest)
		return
	}
	if offset.Abs() > maxClockOffset {
		msg := fmt.Sprintf("your clock is off by %s, at most %s is allowed; sync it with NTP", offset.Round(time.Millisecond), maxClockOffset)
		fmt.Fprintf(c.Log, "refused agent %s: %s\n", a.addr, msg)
		http.Error(w, msg, http.StatusConflict)
		return
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	for _, known := range c.agents {
		if known.id == a.id {
			return
		}
	}
	if len(c.agents) == c.Agents {
		http.Error(w, fmt.Sprintf("this test already has its %d agents", c.Agents), http.StatusConflict)
		return
	}
	c.agents = append(c.agents, a)
	fmt.Fprintf(c.Log, "agent %d of %d: %s\n", len(c.agents), c.Agents, a.addr)
	if len(c.agents) == c.Agents {
		close(c.ready)
	}
}

func clockOffset(ctx context.Context, a *agentState) (time.Duration, error) {
	best, offset := time.Duration(math.MaxInt64), time.Duration(0)
	for range 4 {
		var msg clockMsg
		t0 := time.Now()
		if err := call(ctx, control, "GET", a.url("/clock"), nil, &msg); err != nil {
			return 0, err
		}
		trip := time.Since(t0)
		if msg.Agent != a.id {
			return 0, fmt.Errorf("another agent answers there")
		}
		if trip < best {
			best, offset = trip, msg.Now.Sub(t0.Add(trip/2))
		}
	}
	return offset, nil
}

func (c *Coordinator) start(stop context.Context) error {
	c.mu.Lock()
	startAt := time.Now().Add(c.StartDelay)
	for _, a := range c.agents {
		a.seen = startAt
	}
	agents := c.agents
	c.mu.Unlock()
	fmt.Fprintf(c.Log, "starting in %s\n", c.StartDelay)

	errs := make([]error, len(agents))
	var wg sync.WaitGroup
	for i, a := range agents {
		msg := startMsg{Agent: a.id, StartAt: startAt, Config: c.Config.ForPart(i)}
		if c.Config.Scenario != nil {
			msg.Scenario = c.Config.Scenario.Portable(i, c.Agents)
		}
		wg.Go(func() {
			ctx, cancel := context.WithDeadline(stop, startAt.Add(time.Second))
			defer cancel()
			if err := call(ctx, &http.Client{}, "POST", a.url("/start"), msg, nil); err != nil {
				errs[i] = fmt.Errorf("agent %s didn't start: %w", a.addr, err)
			}
		})
	}
	wg.Wait()
	if stop.Err() != nil {
		return ErrStopped
	}
	return errors.Join(errs...)
}

func (c *Coordinator) stopAgents() {
	var wg sync.WaitGroup
	for _, a := range c.agents {
		wg.Go(func() {
			call(context.Background(), control, "POST", a.url("/stop"), stopMsg{a.id}, nil)
		})
	}
	wg.Wait()
}

func (c *Coordinator) wait(stop context.Context) (stopped bool) {
	check := time.NewTicker(200 * time.Millisecond)
	defer check.Stop()
	stopping := stop.Done()
	for {
		select {
		case <-stopping:
			stopping, stopped = nil, true
			go c.stopAgents()
		case <-c.changed:
		case <-check.C:
		}
		if c.checkAgents() {
			return stopped
		}
	}
}

func (c *Coordinator) checkAgents() (finished bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	finished = true
	for _, a := range c.agents {
		if !a.done && !a.lost && time.Since(a.seen) > lostAfter {
			a.lost = true
			fmt.Fprintf(c.Log, "LOST agent %s: nothing from it since %s\n", a.addr, a.lastAt.Round(time.Second))
			c.closeSeconds()
		}
		finished = finished && (a.done || a.lost)
	}
	return finished
}

func (c *Coordinator) tick(w http.ResponseWriter, r *http.Request) {
	var msg tickMsg
	if !readJSON(w, r, &msg) {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, a := range c.agents {
		if a.id != msg.Agent {
			continue
		}
		t := msg.Tick
		switch {
		case a.lost:
			http.Error(w, "you were given up as lost", http.StatusGone)
			return
		case a.done || t.Second <= a.last:
			return
		}
		a.last, a.lastAt, a.seen = t.Second, t.At, time.Now()
		c.merger.Add(t)
		if t.Final != nil {
			a.done, a.stopped = true, t.Final.Stopped
			c.changed <- struct{}{}
		}
		c.closeSeconds()
		return
	}
	http.Error(w, "unknown agent", http.StatusNotFound)
}

func (c *Coordinator) closeSeconds() {
	upTo, running := math.MaxInt, false
	for _, a := range c.agents {
		if !a.done && !a.lost {
			upTo, running = min(upTo, a.last), true
		}
	}
	for _, sec := range c.merger.Close(upTo) {
		if c.Live != nil && running {
			sec.Print(c.Live)
		}
	}
}
