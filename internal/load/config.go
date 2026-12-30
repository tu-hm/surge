package load

import (
	"fmt"
	"net/http"
	"time"

	"github.com/tu-hm/surge/internal/scenario"
)

type Config struct {
	URL, Method, Body string
	Headers           http.Header

	Scenario   *scenario.Scenario `json:"-"` // replaces URL, Method, Body and Headers
	Thresholds []Threshold        `json:"-"`

	Model string
	VUs   int
	Think time.Duration

	Rate        int
	MaxInFlight int

	Stages []Stage

	Duration time.Duration
	Timeout  time.Duration
	Grace    time.Duration

	Part, Parts int
}

const MaxRate = 100_000

func (c *Config) parts() int { return max(1, c.Parts) }

func (c *Config) share(n int) int {
	return (n + c.parts() - 1 - c.Part) / c.parts()
}

func (c Config) ForPart(part int) Config {
	c.Part = part
	c.MaxInFlight = c.share(c.MaxInFlight)
	return c
}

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

func (c *Config) nextCall() scenario.Call {
	if c.Scenario != nil {
		return c.Scenario.Next()
	}
	return scenario.Call{Method: c.Method, URL: c.URL, Body: c.Body, Header: c.Headers.Clone()}
}

func (c *Config) Length() time.Duration {
	return totalDur(c.plan())
}

func (c *Config) Validate() error {
	maxRate := MaxRate * c.parts()
	if c.Part < 0 || c.Part >= c.parts() {
		return fmt.Errorf("part %d of %d doesn't exist", c.Part, c.parts())
	}
	if c.Scenario == nil {
		if err := scenario.CheckURL(c.URL); err != nil {
			return fmt.Errorf("--url %w", err)
		}
		if err := scenario.CheckMethod(c.Method); err != nil {
			return fmt.Errorf("--method %w", err)
		}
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
		if len(c.Stages) == 0 && (c.Rate <= 0 || c.Rate > maxRate) {
			return fmt.Errorf("--rate must be above 0 and at most %d per process", MaxRate)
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
		if top := maxTarget(c.Stages); top <= 0 || top > float64(maxRate) {
			return fmt.Errorf("--stages needs a highest target above 0 and at most %d per process", MaxRate)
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
