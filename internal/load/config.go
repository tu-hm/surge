package load

import (
	"fmt"
	"net/http"
	"net/url"
	"time"
)

type Config struct {
	URL, Method, Body string
	Headers           http.Header

	Model string
	VUs   int
	Think time.Duration

	Rate        int
	MaxInFlight int

	Stages []Stage

	Duration time.Duration
	Timeout  time.Duration
	Grace    time.Duration
}

const MaxRate = 100_000

func (c *Config) plan() []Stage {
	if len(c.Stages) > 0 {
		return c.Stages
	}
	target := float64(c.VUs)
	if c.Model == "open" {
		target = float64(c.Rate)
	}
	return []Stage{{0, target}, {c.Duration, target}}
}

func (c *Config) Length() time.Duration {
	return totalDur(c.plan())
}

func (c *Config) Validate() error {
	u, err := url.Parse(c.URL)
	switch {
	case c.URL == "":
		return fmt.Errorf("--url is required")
	case err != nil:
		return fmt.Errorf("--url %q: %v", c.URL, err)
	case u.Scheme != "http" && u.Scheme != "https":
		return fmt.Errorf("--url %q: must start with http:// or https://", c.URL)
	case u.Host == "":
		return fmt.Errorf("--url %q: no host", c.URL)
	}
	switch c.Method {
	case "GET", "POST", "PUT", "PATCH", "DELETE":
	default:
		return fmt.Errorf("--method must be GET, POST, PUT, PATCH or DELETE, not %q", c.Method)
	}
	switch c.Model {
	case "closed":
		if len(c.Stages) == 0 && c.VUs < 1 {
			return fmt.Errorf("--vus must be at least 1")
		}
		if c.Think < 0 {
			return fmt.Errorf("--think can't be negative")
		}
	case "open":
		if len(c.Stages) == 0 && (c.Rate <= 0 || c.Rate > MaxRate) {
			return fmt.Errorf("--rate must be above 0 and at most %d", MaxRate)
		}
		if c.MaxInFlight < 1 {
			return fmt.Errorf("--max-in-flight must be at least 1")
		}
	default:
		return fmt.Errorf("--model must be closed or open, not %q", c.Model)
	}
	if len(c.Stages) > 0 {
		if c.Length() <= 0 {
			return fmt.Errorf("--stages must last longer than 0s in total")
		}
		if top := maxTarget(c.Stages); top <= 0 || top > MaxRate {
			return fmt.Errorf("--stages needs a highest target above 0 and at most %d", MaxRate)
		}
	} else if c.Duration <= 0 {
		return fmt.Errorf("--duration must be above 0")
	}
	if c.Timeout <= 0 {
		return fmt.Errorf("--timeout must be above 0")
	}
	if c.Grace < 0 {
		return fmt.Errorf("--grace can't be negative")
	}
	return nil
}
