package load

import "testing"

func TestSharesAddUp(t *testing.T) {
	for parts := 1; parts <= 5; parts++ {
		for n := range 30 {
			sum, low, high := 0, n, 0
			for part := range parts {
				c := Config{Part: part, Parts: parts}
				got := c.share(n)
				sum, low, high = sum+got, min(low, got), max(high, got)
			}
			if sum != n || high-low > 1 {
				t.Errorf("%d over %d parts: sum %d, from %d to %d", n, parts, sum, low, high)
			}
		}
	}
}
