package scenario

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync/atomic"
)

type Request struct {
	Name, Method, URL, Body string
	Weight                  int
	Headers                 map[string]string
}

type Scenario struct {
	Requests   []Request
	Data       string
	Thresholds []string

	compiled []compiled
	cum      []int
	columns  []string
	rows     [][]string
	sent     atomic.Uint64

	part, parts uint64
}

// Call is one request ready to send, with its placeholders filled in.
type Call struct {
	Name, Method, URL, Body string
	Header                  http.Header
}

type compiled struct {
	url, body template
	headers   map[string]template
}

const maxWeight = 1_000_000

// Load reads a scenario file and checks everything in it, so that mistakes
// show up before the first request. The data path is relative to the file.
func Load(path string) (*Scenario, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	s := &Scenario{}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(s); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, fmt.Errorf("%s: unexpected content after the scenario", path)
	}

	if s.Data != "" {
		dataPath := s.Data
		if !filepath.IsAbs(dataPath) {
			dataPath = filepath.Join(filepath.Dir(path), dataPath)
		}
		if s.columns, s.rows, err = readCSV(dataPath); err != nil {
			return nil, err
		}
	}
	if err := s.compile(); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return s, nil
}

func (s *Scenario) compile() error {
	total := 0
	names := map[string]bool{}
	for i := range s.Requests {
		r := &s.Requests[i]
		if r.Name == "" {
			return fmt.Errorf("request %d needs a name", i+1)
		}
		if names[r.Name] {
			return fmt.Errorf("two requests are named %q", r.Name)
		}
		names[r.Name] = true

		if r.Method == "" {
			r.Method = "GET"
		}
		r.Method = strings.ToUpper(r.Method)
		if err := CheckMethod(r.Method); err != nil {
			return fmt.Errorf("request %q: method %w", r.Name, err)
		}
		if r.Weight < 0 || r.Weight > maxWeight {
			return fmt.Errorf("request %q: weight must be from 0 to %d", r.Name, maxWeight)
		}
		total += r.Weight
		s.cum = append(s.cum, total)

		c, err := compileRequest(*r, s.columns)
		if err != nil {
			return fmt.Errorf("request %q: %w", r.Name, err)
		}
		s.compiled = append(s.compiled, c)
		if err := s.checkURLs(c.url); err != nil {
			return fmt.Errorf("request %q: %w", r.Name, err)
		}
	}
	if total == 0 {
		return fmt.Errorf("needs at least one request with a weight above 0")
	}
	return nil
}

func compileRequest(r Request, columns []string) (c compiled, err error) {
	if c.url, err = parseTemplate(r.URL, columns); err != nil {
		return c, fmt.Errorf("url: %w", err)
	}
	if c.body, err = parseTemplate(r.Body, columns); err != nil {
		return c, fmt.Errorf("body: %w", err)
	}
	c.headers = map[string]template{}
	for name, value := range r.Headers {
		if c.headers[name], err = parseTemplate(value, columns); err != nil {
			return c, fmt.Errorf("header %s: %w", name, err)
		}
	}
	return c, nil
}

func (s *Scenario) checkURLs(t template) error {
	if len(t.cols) == 0 {
		if err := CheckURL(t.fill(nil, nil)); err != nil {
			return fmt.Errorf("url %w", err)
		}
		return nil
	}
	for i, row := range s.rows {
		if err := CheckURL(t.fill(row, escapeURL)); err != nil {
			return fmt.Errorf("url with data row %d: %w", i+1, err)
		}
	}
	return nil
}

// Next picks a request by weight and fills it from the next data row,
// starting again at the first row after the last. Safe for concurrent use.
func (s *Scenario) Next() Call {
	return s.call(s.pick(), s.nextRow())
}

func (s *Scenario) pick() int {
	n := rand.IntN(s.cum[len(s.cum)-1])
	return sort.SearchInts(s.cum, n+1)
}

func (s *Scenario) nextRow() []string {
	if len(s.rows) == 0 {
		return nil
	}
	n := (s.sent.Add(1)-1)*max(1, s.parts) + s.part
	return s.rows[n%uint64(len(s.rows))]
}

func (s *Scenario) call(i int, row []string) Call {
	c := s.compiled[i]
	h := make(http.Header, len(c.headers))
	for name, value := range c.headers {
		h.Set(name, value.fill(row, nil))
	}
	return Call{
		Name:   s.Requests[i].Name,
		Method: s.Requests[i].Method,
		URL:    c.url.fill(row, escapeURL),
		Body:   c.body.fill(row, nil),
		Header: h,
	}
}

func CheckMethod(m string) error {
	switch m {
	case "GET", "POST", "PUT", "PATCH", "DELETE":
		return nil
	}
	return fmt.Errorf("must be GET, POST, PUT, PATCH or DELETE, not %q", m)
}

func CheckURL(raw string) error {
	u, err := url.Parse(raw)
	switch {
	case raw == "":
		return fmt.Errorf("is required")
	case err != nil:
		return fmt.Errorf("%q: %v", raw, err)
	case u.Scheme != "http" && u.Scheme != "https":
		return fmt.Errorf("%q: must start with http:// or https://", raw)
	case u.Host == "":
		return fmt.Errorf("%q: no host", raw)
	}
	return nil
}
