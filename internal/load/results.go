package load

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/tu-hm/surge/internal/hist"
)

// A nil latency is written as null: nothing succeeded, so there is no value.
type results struct {
	Model       string                   `json:"model"`
	Stopped     bool                     `json:"stopped"`
	DurationS   float64                  `json:"duration_s"`
	Requests    int64                    `json:"requests"`
	AchievedRPS float64                  `json:"achieved_rps"`
	Errors      map[string]int64         `json:"errors"`
	Interrupted int64                    `json:"interrupted"`
	Dropped     int64                    `json:"dropped"`
	Connections int64                    `json:"connections"`
	CPUPeakPct  float64                  `json:"cpu_peak_pct"`
	LatencyMS   map[string]*float64      `json:"latency_ms"`
	StatusCodes map[string]int64         `json:"status_codes"`
	ByRequest   map[string]requestResult `json:"by_request"`
	Thresholds  []Verdict                `json:"thresholds"`
	Series      []secondResult           `json:"series"`
}

type requestResult struct {
	Requests int64    `json:"requests"`
	Errors   int64    `json:"errors"`
	P95MS    *float64 `json:"p95_ms"`
}

type secondResult struct {
	T        float64  `json:"t"`
	Requests int64    `json:"requests"`
	P95MS    *float64 `json:"p95_ms"`
	Errors   int64    `json:"errors"`
	Dropped  int64    `json:"dropped"`
}

func (s *Stats) results() results {
	r := results{
		Model:       s.cfg.Model,
		Stopped:     s.stopped,
		DurationS:   round3(s.sending.Seconds()),
		Requests:    s.total,
		AchievedRPS: round3(s.throughput()),
		Errors:      map[string]int64{},
		Interrupted: s.classes["interrupted"],
		Dropped:     s.dropped,
		Connections: s.conns,
		CPUPeakPct:  round3(s.peakCPU()),
		LatencyMS:   map[string]*float64{"max": millis(&s.ok, s.ok.Max())},
		StatusCodes: map[string]int64{},
		ByRequest:   map[string]requestResult{},
		Thresholds:  s.Verdicts(),
		Series:      []secondResult{},
	}
	for _, c := range errorClasses {
		r.Errors[c] = s.classes[c]
	}
	for _, p := range percentiles {
		r.LatencyMS[fmt.Sprintf("p%g", p)] = millis(&s.ok, s.ok.Percentile(p))
	}
	for code, n := range s.codes {
		r.StatusCodes[strconv.Itoa(code)] = n
	}
	for _, name := range s.requestNames() {
		b := s.request(name)
		r.ByRequest[name] = requestResult{b.total, b.errors, millis(&b.ok, b.ok.Percentile(95))}
	}
	for _, sec := range s.seconds {
		out := secondResult{T: round3(sec.At.Seconds()), Requests: sec.Done, Errors: sec.Errors, Dropped: sec.Dropped}
		if sec.OK > 0 {
			out.P95MS = toMillis(sec.P95)
		}
		r.Series = append(r.Series, out)
	}
	return r
}

func millis(h *hist.Hist, d time.Duration) *float64 {
	if h.Total() == 0 {
		return nil
	}
	return toMillis(d)
}

func toMillis(d time.Duration) *float64 {
	ms := round3(float64(d) / float64(time.Millisecond))
	return &ms
}

func round3(f float64) float64 { return math.Round(f*1000) / 1000 }

// CheckWritable finds out before the run whether WriteJSON will work.
func CheckWritable(path string) error {
	if info, err := os.Stat(path); err == nil && info.IsDir() {
		return fmt.Errorf("%s is a directory", path)
	}
	f, err := tempBeside(path)
	if err != nil {
		return err
	}
	f.Close()
	return os.Remove(f.Name())
}

// WriteJSON goes through a temporary file and a rename, so path never holds
// a half-written result.
func (s *Stats) WriteJSON(path string) (err error) {
	f, err := tempBeside(path)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			os.Remove(f.Name())
		}
	}()

	enc := json.NewEncoder(f)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	err = enc.Encode(s.results())
	if err == nil {
		err = f.Chmod(0o644)
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

func tempBeside(path string) (*os.File, error) {
	return os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".tmp-*")
}
