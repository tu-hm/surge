package hist

import (
	"encoding/json"
	"math/rand/v2"
	"strings"
	"testing"
)

func TestJSONRoundTripIsExact(t *testing.T) {
	r := rand.New(rand.NewPCG(5, 6))
	var h, got Hist
	for range 10_000 {
		h.Record(sample(r))
	}
	raw, err := json.Marshal(&h)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if got != h {
		t.Error("the histogram changed on its way through JSON")
	}
}

func TestUnmarshalRefuses(t *testing.T) {
	for in, want := range map[string]string{
		`{"growth":0.02,"n_buckets":2000,"buckets":{}}`:         "growth 0.02",
		`{"growth":0.01,"n_buckets":1000,"buckets":{}}`:         "1000 buckets",
		`{"growth":0.01,"n_buckets":2000,"buckets":{"2000":1}}`: "bad bucket 2000",
		`{"growth":0.01,"n_buckets":2000,"buckets":{"5":-1}}`:   "count -1",
	} {
		var h Hist
		if err := json.Unmarshal([]byte(in), &h); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got error %v, want it to mention %q", in, err, want)
		}
	}
}
