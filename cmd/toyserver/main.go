// toyserver: a test target for surge with fault knobs.
//
//	go run ./cmd/toyserver -delay 5ms -jitter 20ms -freeze 1s@10s -error 2% -concurrency 50
//
// GET  /count  how many requests the server has received
// POST /reset  zero the count and restart the freeze clock
// anything else is a normal request
package main

import (
	"flag"
	"fmt"
	"log"
	"math/rand/v2"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

func main() {
	addr := flag.String("addr", ":8080", "listen address")
	delay := flag.Duration("delay", 0, "fixed delay on every request, e.g. 5ms")
	jitter := flag.Duration("jitter", 0, "random extra delay from 0 up to this, e.g. 20ms")
	freeze := flag.String("freeze", "", "FOR@AT: block all requests for FOR, starting AT after the first request, e.g. 1s@10s")
	errFlag := flag.String("error", "0%", "share of requests that return HTTP 500, e.g. 2%")
	conc := flag.Int("concurrency", 0, "max requests served at once, the rest queue (0 = unlimited)")
	flag.Parse()

	var freezeFor, freezeAt time.Duration
	if *freeze != "" {
		forStr, atStr, ok := strings.Cut(*freeze, "@")
		var err1, err2 error
		freezeFor, err1 = time.ParseDuration(forStr)
		freezeAt, err2 = time.ParseDuration(atStr)
		if !ok || err1 != nil || err2 != nil {
			log.Fatalf("bad -freeze %q, want e.g. 1s@10s", *freeze)
		}
	}
	errPct, err := strconv.ParseFloat(strings.TrimSuffix(*errFlag, "%"), 64)
	if err != nil {
		log.Fatalf("bad -error %q, want e.g. 2%%", *errFlag)
	}

	var count atomic.Int64
	var firstNano atomic.Int64 // when the first request arrived (0 = none yet)
	var slots chan struct{}
	if *conc > 0 {
		slots = make(chan struct{}, *conc)
	}

	http.HandleFunc("GET /count", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintln(w, count.Load())
	})
	http.HandleFunc("POST /reset", func(w http.ResponseWriter, r *http.Request) {
		count.Store(0)
		firstNano.Store(0)
		fmt.Fprintln(w, "reset")
	})
	http.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		count.Add(1)
		firstNano.CompareAndSwap(0, time.Now().UnixNano())

		if slots != nil { // concurrency limit: wait for a free slot
			slots <- struct{}{}
			defer func() { <-slots }()
		}
		if freezeFor > 0 { // freeze window: hold the request until it ends
			start := time.Unix(0, firstNano.Load()).Add(freezeAt)
			end := start.Add(freezeFor)
			if now := time.Now(); now.After(start) && now.Before(end) {
				time.Sleep(end.Sub(now))
			}
		}
		d := *delay
		if *jitter > 0 {
			d += time.Duration(rand.Int64N(int64(*jitter)))
		}
		time.Sleep(d)

		if errPct > 0 && rand.Float64()*100 < errPct {
			http.Error(w, "injected error", http.StatusInternalServerError)
			return
		}
		w.Write([]byte("ok\n"))
	})

	log.Printf("toyserver listening on %s", *addr)
	log.Fatal(http.ListenAndServe(*addr, nil))
}