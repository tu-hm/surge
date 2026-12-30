package dist

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/tu-hm/surge/internal/load"
)

const resendEvery = 500 * time.Millisecond

type Agent struct {
	Coordinator string
	ResultsDir  string
	GiveUpAfter time.Duration
	Log         io.Writer

	clockSkew time.Duration

	id     string
	starts chan startMsg
	cancel context.CancelFunc
}

func (a *Agent) Run(stop context.Context, ln net.Listener) error {
	a.id = rand.Text()
	a.starts = make(chan startMsg, 1)
	a.Coordinator = strings.TrimRight(a.Coordinator, "/")
	stop, a.cancel = context.WithCancel(stop)
	defer a.cancel()

	mux := http.NewServeMux()
	mux.HandleFunc("GET /clock", a.clock)
	mux.HandleFunc("POST /start", a.start)
	mux.HandleFunc("POST /stop", a.stop)
	srv := &http.Server{Handler: mux}
	go srv.Serve(ln)
	defer srv.Close()

	if err := a.register(stop, ln.Addr().String()); err != nil {
		return err
	}
	fmt.Fprintf(a.Log, "registered with %s, waiting for the start\n", a.Coordinator)

	select {
	case <-stop.Done():
		return ErrStopped
	case msg := <-a.starts:
		return a.run(stop, msg)
	}
}

func (a *Agent) now() time.Time { return time.Now().Add(a.clockSkew) }

func (a *Agent) clock(w http.ResponseWriter, r *http.Request) {
	json.NewEncoder(w).Encode(clockMsg{a.id, a.now()})
}

func (a *Agent) start(w http.ResponseWriter, r *http.Request) {
	var msg startMsg
	if !readJSON(w, r, &msg) {
		return
	}
	if msg.Agent != a.id {
		http.Error(w, "wrong agent ID", http.StatusForbidden)
		return
	}
	if msg.Scenario != nil {
		var err error
		if msg.Config.Scenario, err = msg.Scenario.Open(); err != nil {
			http.Error(w, "scenario: "+err.Error(), http.StatusBadRequest)
			return
		}
	}
	if err := msg.Config.Validate(); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if late := a.now().Sub(msg.StartAt); late >= 0 {
		http.Error(w, fmt.Sprintf("the start time passed %s ago", late.Round(time.Millisecond)), http.StatusConflict)
		return
	}
	select {
	case a.starts <- msg:
	default:
		http.Error(w, "already started", http.StatusConflict)
	}
}

func (a *Agent) stop(w http.ResponseWriter, r *http.Request) {
	var msg stopMsg
	if !readJSON(w, r, &msg) {
		return
	}
	if msg.Agent != a.id {
		http.Error(w, "wrong agent ID", http.StatusForbidden)
		return
	}
	a.cancel()
}

func (a *Agent) register(stop context.Context, addr string) error {
	client := &http.Client{Timeout: 10 * time.Second}
	for first := true; ; first = false {
		err := call(stop, client, "POST", a.Coordinator+"/register", registerMsg{a.id, addr}, nil)
		if no := (refusal{}); errors.As(err, &no) {
			return fmt.Errorf("the coordinator refused: %w", err)
		}
		if err == nil {
			return nil
		}
		if stop.Err() != nil {
			return ErrStopped
		}
		if first {
			fmt.Fprintf(a.Log, "can't reach the coordinator yet, will keep trying: %v\n", err)
		}
		select {
		case <-stop.Done():
			return ErrStopped
		case <-time.After(resendEvery):
		}
	}
}

func (a *Agent) run(stop context.Context, msg startMsg) error {
	if w := load.FileLimitWarning(msg.Config); w != "" {
		fmt.Fprintln(a.Log, w)
	}
	start := time.Now().Add(msg.StartAt.Sub(a.now()))
	select {
	case <-stop.Done():
		return ErrStopped
	case <-time.After(time.Until(start)):
	}
	fmt.Fprintf(a.Log, "running part %d of %d for %s\n", msg.Config.Part+1, msg.Config.Parts, msg.Config.Length())

	q := &queue{more: make(chan struct{}, 1)}
	sendCtx, giveUp := context.WithCancel(context.Background())
	defer giveUp()
	sent := make(chan error, 1)
	go func() {
		err := a.sendTicks(sendCtx, q)
		if no := (refusal{}); errors.As(err, &no) {
			fmt.Fprintf(a.Log, "stopping: the coordinator refused our results: %v\n", err)
			a.cancel()
		}
		sent <- err
	}()

	stats := load.RunFrom(stop, msg.Config, start, q.push)
	time.AfterFunc(a.GiveUpAfter, giveUp)
	if err := <-sent; err != nil {
		path := filepath.Join(a.ResultsDir, "surge-agent-"+a.id+".json")
		if writeErr := stats.WriteJSON(path); writeErr != nil {
			return errors.Join(err, writeErr)
		}
		return fmt.Errorf("the coordinator doesn't have all our results, so they are in %s: %w", path, err)
	}
	if stats.Stopped() {
		return errors.New("the test was stopped early")
	}
	fmt.Fprintln(a.Log, "done, the coordinator has the results")
	return nil
}

func (a *Agent) sendTicks(ctx context.Context, q *queue) error {
	client := &http.Client{Timeout: 2 * time.Second}
	var lastErr error
	for {
		t, err := q.pop(ctx)
		if err != nil {
			return errors.Join(err, lastErr)
		}
		for {
			err := call(ctx, client, "POST", a.Coordinator+"/tick", tickMsg{a.id, t}, nil)
			if err == nil {
				break
			}
			if no := (refusal{}); errors.As(err, &no) {
				return err
			}
			if ctx.Err() != nil {
				return fmt.Errorf("can't reach the coordinator: %w", cmp.Or(lastErr, err))
			}
			lastErr = err
			select {
			case <-ctx.Done():
			case <-time.After(resendEvery):
			}
		}
		if t.Final != nil {
			return nil
		}
	}
}

type queue struct {
	mu    sync.Mutex
	ticks []load.Tick
	more  chan struct{}
}

func (q *queue) push(t load.Tick) {
	q.mu.Lock()
	q.ticks = append(q.ticks, t)
	q.mu.Unlock()
	select {
	case q.more <- struct{}{}:
	default:
	}
}

func (q *queue) pop(ctx context.Context) (load.Tick, error) {
	for {
		q.mu.Lock()
		if len(q.ticks) > 0 {
			t := q.ticks[0]
			q.ticks = q.ticks[1:]
			q.mu.Unlock()
			return t, nil
		}
		q.mu.Unlock()
		select {
		case <-q.more:
		case <-ctx.Done():
			return load.Tick{}, ctx.Err()
		}
	}
}
