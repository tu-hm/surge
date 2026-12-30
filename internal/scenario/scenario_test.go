package scenario

import (
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func write(t *testing.T, scenario, csv string) string {
	t.Helper()
	dir := t.TempDir()
	for name, content := range map[string]string{"s.json": scenario, "d.csv": csv} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return filepath.Join(dir, "s.json")
}

func TestPickFollowsWeights(t *testing.T) {
	s, err := Load(write(t, `{"requests": [
		{"name": "a", "weight": 70, "url": "http://x"},
		{"name": "never", "weight": 0, "url": "http://x"},
		{"name": "b", "weight": 20, "url": "http://x"},
		{"name": "c", "weight": 10, "url": "http://x"}]}`, ""))
	if err != nil {
		t.Fatal(err)
	}
	const n = 100_000
	got := map[string]int{}
	for range n {
		got[s.Next().Name]++
	}
	for name, want := range map[string]float64{"a": 70, "never": 0, "b": 20, "c": 10} {
		if pct := float64(got[name]) / n * 100; math.Abs(pct-want) > 1 || (want == 0 && pct != 0) {
			t.Errorf("%s: %.2f%% of requests, want %v%%", name, pct, want)
		}
	}
}

func TestNextFillsRowsInOrderAndWraps(t *testing.T) {
	s, err := Load(write(t, `{"data": "d.csv", "requests": [{"name": "a", "weight": 1, "method": "post",
		"url": "http://x/{{term}}?q={{term}}", "headers": {"x-user": "u-{{ user }}"}, "body": "{\"u\":{\"n\":\"{{user}}\"}}"}]}`,
		"\ufeffuser,term\nan,a b&c\n{{term}},50%+1\n"))
	if err != nil {
		t.Fatal(err)
	}
	first := Call{Name: "a", Method: "POST", URL: "http://x/a%20b%26c?q=a%20b%26c", Body: `{"u":{"n":"an"}}`}
	second := Call{Name: "a", Method: "POST", URL: "http://x/50%25%2B1?q=50%25%2B1", Body: `{"u":{"n":"{{term}}"}}`}
	users := []string{"u-an", "u-{{term}}", "u-an"}
	for i, want := range []Call{first, second, first} {
		got := s.Next()
		if got.Name != want.Name || got.Method != want.Method || got.URL != want.URL || got.Body != want.Body ||
			got.Header.Get("X-User") != users[i] {
			t.Errorf("request %d: got %+v, want %+v with X-User %s", i, got, want, users[i])
		}
	}
}

func TestLoadRejects(t *testing.T) {
	req := func(fields string) string { return `{"data": "d.csv", "requests": [{` + fields + `}]}` }
	const csv = "id\n1\n"
	tests := []struct{ name, scenario, csv, want string }{
		{"no requests", `{}`, csv, "weight above 0"},
		{"all weights 0", req(`"name": "a", "weight": 0, "url": "http://x"`), csv, "weight above 0"},
		{"negative weight", req(`"name": "a", "weight": -1, "url": "http://x"`), csv, "weight must be"},
		{"misspelled field", req(`"name": "a", "wieght": 1, "url": "http://x"`), csv, "wieght"},
		{"two documents", req(`"name": "a", "weight": 1, "url": "http://x"`) + `{}`, csv, "after the scenario"},
		{"no name", req(`"weight": 1, "url": "http://x"`), csv, "needs a name"},
		{"same name twice", `{"requests": [{"name": "a", "weight": 1, "url": "http://x"}, {"name": "a", "weight": 1, "url": "http://x"}]}`, csv, "two requests"},
		{"bad method", req(`"name": "a", "weight": 1, "method": "FETCH", "url": "http://x"`), csv, "FETCH"},
		{"no scheme", req(`"name": "a", "weight": 1, "url": "localhost:8080"`), csv, "http://"},
		{"unknown column in url", req(`"name": "a", "weight": 1, "url": "http://x/{{missing}}"`), csv, "{{missing}}"},
		{"unknown column in body", req(`"name": "a", "weight": 1, "url": "http://x", "body": "{{missing}}"`), csv, "{{missing}}"},
		{"unknown column in header", req(`"name": "a", "weight": 1, "url": "http://x", "headers": {"A": "{{missing}}"}`), csv, "{{missing}}"},
		{"placeholder without data", `{"requests": [{"name": "a", "weight": 1, "url": "http://x/{{id}}"}]}`, csv, "{{id}}"},
		{"bad url in one row", req(`"name": "a", "weight": 1, "url": "http://x:{{id}}/"`), "id\n80\nport\n", "row 2"},
		{"header-only csv", req(`"name": "a", "weight": 1, "url": "http://x"`), "id\n", "at least one data row"},
		{"uneven csv", req(`"name": "a", "weight": 1, "url": "http://x"`), "id\n1,2\n", "wrong number of fields"},
	}
	for _, tt := range tests {
		_, err := Load(write(t, tt.scenario, tt.csv))
		if err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s: got error %v, want it to mention %q", tt.name, err, tt.want)
		}
	}
}
