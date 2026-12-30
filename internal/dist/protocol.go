package dist

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/tu-hm/surge/internal/load"
	"github.com/tu-hm/surge/internal/scenario"
)

const maxBody = 256 << 20

type registerMsg struct {
	Agent string `json:"agent"`
	Addr  string `json:"addr"`
}

type clockMsg struct {
	Agent string    `json:"agent"`
	Now   time.Time `json:"now"`
}

type startMsg struct {
	Agent    string             `json:"agent"`
	StartAt  time.Time          `json:"start_at"`
	Config   load.Config        `json:"config"`
	Scenario *scenario.Portable `json:"scenario,omitempty"`
}

type stopMsg struct {
	Agent string `json:"agent"`
}

type tickMsg struct {
	Agent string    `json:"agent"`
	Tick  load.Tick `json:"tick"`
}

type refusal struct{ reason string }

func (r refusal) Error() string { return r.reason }

func call(ctx context.Context, client *http.Client, method, url string, in, out any) error {
	raw, err := json.Marshal(in)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, method, url, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if err != nil {
		return err
	}
	if resp.StatusCode != http.StatusOK {
		return refusal{fmt.Sprintf("%s (HTTP %d)", strings.TrimSpace(string(body)), resp.StatusCode)}
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(body, out)
}

func readJSON(w http.ResponseWriter, r *http.Request, into any) bool {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody)).Decode(into); err != nil {
		http.Error(w, "bad request: "+err.Error(), http.StatusBadRequest)
		return false
	}
	return true
}
