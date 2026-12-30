package main

import (
	"flag"
	"fmt"
	"net/http"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/tu-hm/surge/internal/load"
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

func main() {
	if len(os.Args) < 2 || os.Args[1] != "run" {
		fmt.Fprintln(os.Stderr, "Usage: surge run --url URL [flags]   (surge run -h lists the flags)")
		os.Exit(2)
	}

	cfg := load.Config{Headers: http.Header{}}
	fs := flag.NewFlagSet("run", flag.ExitOnError)
	fs.StringVar(&cfg.URL, "url", "", "target URL, http:// or https:// (required)")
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
	fs.Parse(os.Args[2:])

	if fs.NArg() > 0 {
		fail(fmt.Errorf("unexpected argument %q", fs.Arg(0)))
	}
	cfg.Method = strings.ToUpper(cfg.Method)
	if err := checkModelFlags(fs, cfg.Model); err != nil {
		fail(err)
	}
	if err := cfg.Validate(); err != nil {
		fail(err)
	}

	if cfg.Model == "open" {
		fmt.Printf("surge · open model · %d req/s · %s\n", cfg.Rate, cfg.Duration)
		load.RunOpen(cfg).Print(os.Stdout)
		return
	}
	fmt.Printf("surge · closed model · %d users · %s\n", cfg.VUs, cfg.Duration)
	load.RunClosed(cfg).Print(os.Stdout)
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
