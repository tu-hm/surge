package load

import (
	"math"
	"testing"
	"time"
)

func TestParseStagesRejectsBadInput(t *testing.T) {
	for _, in := range []string{"", "30s:50,", "30s", "x:50", "30s:x", "-1s:50", "30s:-1", "30s:NaN", "30s:Inf"} {
		if got, err := ParseStages(in); err == nil {
			t.Errorf("%q: got %v, want an error", in, got)
		}
	}
}

func TestTargetAt(t *testing.T) {
	stages, err := ParseStages("10s:100,10s:100,0s:40,10s:0")
	if err != nil {
		t.Fatal(err)
	}
	for sec, want := range map[int]float64{0: 0, 5: 50, 10: 100, 15: 100, 20: 40, 25: 20, 30: 0, 99: 0} {
		if got := TargetAt(stages, time.Duration(sec)*time.Second); got != want {
			t.Errorf("at %ds: got %v, want %v", sec, got, want)
		}
	}
}

func TestDueAtFollowsTheTarget(t *testing.T) {
	tests := []struct {
		stages string
		want   []int
	}{
		{"0s:10,2s:10", []int{10, 10}},
		{"4s:80,2s:80,4s:0", []int{10, 30, 50, 70, 80, 80, 70, 50, 30, 10}},
		{"4s:0.5", []int{1, 0, 0, 0}},
		{"2s:0,0s:100,1s:100", []int{0, 0, 100}},
		{"2s:1,0s:1000,1s:1000", []int{1, 0, 1000}},
	}
	for _, tt := range tests {
		stages, err := ParseStages(tt.stages)
		if err != nil {
			t.Fatal(err)
		}
		got := make([]int, len(tt.want))
		var last time.Duration
		for i := 0; ; i++ {
			at, ok := dueAt(stages, i)
			if !ok {
				break
			}
			if at < last || at >= totalDur(stages) {
				t.Fatalf("%s: request %d due at %v, after one at %v", tt.stages, i, at, last)
			}
			last = at
			got[int(at/time.Second)]++
		}
		for sec := range got {
			if math.Abs(float64(got[sec]-tt.want[sec])) > 1 {
				t.Errorf("%s: got %v per second, want %v (±1)", tt.stages, got, tt.want)
				break
			}
		}
	}
}
