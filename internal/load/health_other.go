//go:build !darwin && !linux

package load

import "time"

func cpuTime() time.Duration { return 0 }

func fileLimit() (limit uint64, ok bool) { return 0, false }
