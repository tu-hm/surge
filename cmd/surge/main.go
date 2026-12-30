package main

import (
	"context"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"runtime/pprof"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/tu-hm/surge/internal/dist"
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

const usage = `Usage:
  surge run         (--url URL | --scenario FILE) [flags]              test from this machine
  surge coordinator --agents N (--url URL | --scenario FILE) [flags]   split a test over N agents
  surge agent       --coordinator URL [flags]                          be one of them
Add -h to a command to list its flags.`

func main() {
	commands := map[string]func([]string) int{"run": run, "coordinator": coordinator, "agent": agent}
	if len(os.Args) < 2 || commands[os.Args[1]] == nil {
		fmt.Fprintln(os.Stderr, usage)
		os.Exit(2)
	}
	os.Exit(commands[os.Args[1]](os.Args[2:]))
}

type test struct {
	cfg  load.Config
	size string
	out  string
}

func parseTest(fs *flag.FlagSet, args []string, parts *int) test {
	cfg := load.Config{Headers: http.Header{}}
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
	fs.Parse(args)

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
	if *parts < 1 {
		fail(fmt.Errorf("--agents must be at least 1"))
	}
	if cfg.Parts = *parts; cfg.Model == "open" && cfg.MaxInFlight < *parts {
		fail(fmt.Errorf("--max-in-flight must be at least 1 per agent"))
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
	return test{cfg, size, *out}
}

func run(args []string) int {
	fs := flag.NewFlagSet("run", flag.ExitOnError)
	profile := fs.String("cpuprofile", "", "write a CPU profile of surge itself to this file")
	parts := 1
	t := parseTest(fs, args, &parts)

	if *profile != "" {
		f, err := os.Create(*profile)
		if err != nil {
			fail(fmt.Errorf("--cpuprofile: %w", err))
		}
		defer f.Close()
		if err := pprof.StartCPUProfile(f); err != nil {
			fail(fmt.Errorf("--cpuprofile: %w", err))
		}
		defer pprof.StopCPUProfile()
	}
	if w := load.FileLimitWarning(t.cfg); w != "" {
		fmt.Fprintln(os.Stderr, w)
	}
	fmt.Printf("surge · %s model · %s · %s\n", t.cfg.Model, t.size, t.cfg.Length())
	stop := stopSignal(fmt.Sprintf("stopping: waiting up to %s for in-flight requests", t.cfg.Grace))
	return finish(load.Run(stop, t.cfg, os.Stderr), t.out)
}

func coordinator(args []string) int {
	fs := flag.NewFlagSet("coordinator", flag.ExitOnError)
	listen := fs.String("listen", ":9000", "address the agents connect to")
	agents := fs.Int("agents", 1, "number of agents to wait for; rate, users and max in flight are totals, split over them")
	t := parseTest(fs, args, agents)

	ln, err := net.Listen("tcp", *listen)
	if err != nil {
		fail(fmt.Errorf("--listen: %w", err))
	}
	fmt.Printf("surge · %s model · %s · %s · %d agents\n", t.cfg.Model, t.size, t.cfg.Length(), *agents)
	stop := stopSignal("stopping the agents")
	c := &dist.Coordinator{Config: t.cfg, Agents: *agents, StartDelay: 5 * time.Second, Live: os.Stderr, Log: os.Stderr}
	stats, err := c.Run(stop, ln)
	if err != nil {
		fmt.Fprintln(os.Stderr, "surge:", err)
		return 3
	}
	return finish(stats, t.out)
}

func agent(args []string) int {
	fs := flag.NewFlagSet("agent", flag.ExitOnError)
	listen := fs.String("listen", ":9001", "address the coordinator connects to; with no host, it uses the one this agent calls from")
	url := fs.String("coordinator", "", "the coordinator's URL, e.g. http://10.0.0.1:9000 (required)")
	fs.Parse(args)
	if fs.NArg() > 0 {
		fail(fmt.Errorf("unexpected argument %q", fs.Arg(0)))
	}
	if err := scenario.CheckURL(*url); err != nil {
		fail(fmt.Errorf("--coordinator %w", err))
	}
	ln, err := net.Listen("tcp", *listen)
	if err != nil {
		fail(fmt.Errorf("--listen: %w", err))
	}
	a := &dist.Agent{Coordinator: *url, GiveUpAfter: 10 * time.Second, Log: os.Stderr}
	if err := a.Run(stopSignal("stopping"), ln); err != nil {
		fmt.Fprintln(os.Stderr, "surge:", err)
		return 3
	}
	return 0
}

func stopSignal(message string) context.Context {
	stop, unregister := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	go func() {
		<-stop.Done()
		unregister()
		fmt.Fprintf(os.Stderr, "\n%s (Ctrl+C again to quit now)\n", message)
	}()
	return stop
}

func finish(stats *load.Stats, out string) int {
	stats.Print(os.Stdout)
	if out != "" {
		if err := stats.WriteJSON(out); err != nil {
			fmt.Fprintln(os.Stderr, "surge: --out:", err)
			return 2
		}
	}
	switch {
	case stats.Stopped():
		return 3
	case stats.Failed():
		return 1
	}
	return 0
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
