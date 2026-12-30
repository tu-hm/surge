package main

import (
	"context"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/tu-hm/surge/internal/load"
	"github.com/tu-hm/surge/internal/scenario"
)

type headerFlag http.Header

func (h headerFlag) String() string { return "" }

func (h headerFlag) Set(v string) error {
	name, value, ok := strings.Cut(v, ":")
	name = strings.TrimSpace(name)
	if !ok || name == "" {
		return fmt.Errorf("want \"Name: value\"")
	}
	http.Header(h).Add(name, strings.TrimSpace(value))
	return nil
}

type listFlag []string

func (l *listFlag) String() string { return "" }

func (l *listFlag) Set(v string) error {
	*l = append(*l, v)
	return nil
}

func main() {
	if len(os.Args) < 2 || os.Args[1] != "run" {
		fmt.Fprintln(os.Stderr, "Usage: surge run (--url URL | --scenario FILE) [flags]   (surge run -h lists the flags)")
		os.Exit(2)
	}

	cfg := load.Config{Headers: http.Header{}}
	fs := flag.NewFlagSet("run", flag.ExitOnError)
	fs.StringVar(&cfg.URL, "url", "", "target URL, http:// or https:// (required without --scenario)")
	fs.StringVar(&cfg.Method, "method", "GET", "GET, POST, PUT, PATCH or DELETE")
	fs.Var(headerFlag(cfg.Headers), "header", "request header \"Name: value\" (repeatable)")
	fs.StringVar(&cfg.Body, "body", "", "request body")
	fs.StringVar(&cfg.Model, "model", "closed", "closed (fixed users) or open (fixed request rate)")
	fs.IntVar(&cfg.VUs, "vus", 10, "closed model: number of virtual users")
	fs.DurationVar(&cfg.Think, "think", 0, "closed model: pause after each response, e.g. 100ms")
	fs.IntVar(&cfg.Rate, "rate", 0, "open model: requests to start per second (required)")
	fs.IntVar(&cfg.MaxInFlight, "max-in-flight", 1000, "open model: max concurrent requests, the rest are dropped and counted")
	fs.DurationVar(&cfg.Duration, "duration", 10*time.Second, "how long to keep starting requests")
	fs.DurationVar(&cfg.Timeout, "timeout", 10*time.Second, "per-request timeout, including reading the body")
	fs.DurationVar(&cfg.Grace, "grace", 5*time.Second, "after Ctrl+C: how long to wait for in-flight requests")
	stages := fs.String("stages", "", "ramp the load, DURATION:TARGET,... e.g. 30s:50,2m:50,30s:0 (targets are users or req/s)")
	scenarioPath := fs.String("scenario", "", "JSON file with weighted requests, a CSV data feed and thresholds (instead of --url)")
	var rules listFlag
	fs.Var(&rules, "threshold", "fail with exit code 1 unless it holds: \"p95<300ms\" or \"errors<1%\" (repeatable)")
	out := fs.String("out", "", "write the results as JSON to this file")
	fs.Parse(os.Args[2:])

	if fs.NArg() > 0 {
		fail(fmt.Errorf("unexpected argument %q", fs.Arg(0)))
	}
	cfg.Method = strings.ToUpper(cfg.Method)
	if err := checkModelFlags(fs, cfg.Model); err != nil {
		fail(err)
	}
	if isSet(fs, "stages") {
		for _, name := range []string{"vus", "rate", "duration"} {
			if isSet(fs, name) {
				fail(fmt.Errorf("--%s can't be combined with --stages", name))
			}
		}
		var err error
		if cfg.Stages, err = load.ParseStages(*stages); err != nil {
			fail(fmt.Errorf("--stages: %w", err))
		}
	}
	if isSet(fs, "scenario") {
		for _, name := range []string{"url", "method", "header", "body"} {
			if isSet(fs, name) {
				fail(fmt.Errorf("--%s can't be combined with --scenario", name))
			}
		}
		var err error
		if cfg.Scenario, err = scenario.Load(*scenarioPath); err != nil {
			fail(fmt.Errorf("--scenario: %w", err))
		}
		rules = append(slices.Clone(cfg.Scenario.Thresholds), rules...)
	}
	for _, rule := range rules {
		t, err := load.ParseThreshold(rule)
		if err != nil {
			fail(err)
		}
		cfg.Thresholds = append(cfg.Thresholds, t)
	}
	if err := cfg.Validate(); err != nil {
		fail(err)
	}

	if isSet(fs, "out") {
		if err := load.CheckWritable(*out); err != nil {
			fail(fmt.Errorf("--out: %w", err))
		}
	}

	size := fmt.Sprintf("%d users", cfg.VUs)
	if cfg.Model == "open" {
		size = fmt.Sprintf("%d req/s", cfg.Rate)
	}
	if cfg.Stages != nil {
		size = "stages " + *stages
	}
	fmt.Printf("surge · %s model · %s · %s\n", cfg.Model, size, cfg.Length())

	stop, unregister := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	go func() {
		<-stop.Done()
		unregister()
		fmt.Fprintf(os.Stderr, "\nstopping: waiting up to %s for in-flight requests (Ctrl+C again to quit now)\n", cfg.Grace)
	}()

	stats := load.Run(stop, cfg, os.Stderr)
	stats.Print(os.Stdout)
	if *out != "" {
		if err := stats.WriteJSON(*out); err != nil {
			fail(fmt.Errorf("--out: %w", err))
		}
	}
	switch {
	case stats.Stopped():
		os.Exit(3)
	case stats.Failed():
		os.Exit(1)
	}
}

func isSet(fs *flag.FlagSet, name string) bool {
	found := false
	fs.Visit(func(f *flag.Flag) { found = found || f.Name == name })
	return found
}

func checkModelFlags(fs *flag.FlagSet, model string) error {
	other := map[string][]string{
		"closed": {"rate", "max-in-flight"},
		"open":   {"vus", "think"},
	}[model]
	var err error
	fs.Visit(func(f *flag.Flag) {
		if err == nil && slices.Contains(other, f.Name) {
			err = fmt.Errorf("--%s doesn't apply to --model %s", f.Name, model)
		}
	})
	return err
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "surge:", err)
	os.Exit(2)
}
