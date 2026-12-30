package load

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net"
	"runtime"
	"syscall"
	"time"
)

const maxCPU = 80.0

const minCPUSpan = 500 * time.Millisecond

func cpuPercent(used, wall time.Duration) float64 {
	return float64(used) / float64(wall) / float64(runtime.NumCPU()) * 100
}

func (s *Stats) peakCPU() float64 {
	peak := 0.0
	for _, sec := range s.seconds {
		peak = max(peak, sec.CPU)
	}
	return peak
}

func (s *Stats) dial(ctx context.Context, network, addr string) (net.Conn, error) {
	var d net.Dialer
	conn, err := d.DialContext(ctx, network, addr)
	s.count(err)
	return conn, err
}

func (s *Stats) count(dialErr error) {
	switch err := dialErr; {
	case err == nil:
		s.dialed.Add(1)
	case errors.Is(err, syscall.EADDRNOTAVAIL):
		s.dialNoPort.Add(1)
	case errors.Is(err, syscall.EMFILE), errors.Is(err, syscall.ENFILE):
		s.dialNoFile.Add(1)
	}
}

const spareFiles = 50

func FileLimitWarning(cfg Config) string {
	need := uint64(math.Ceil(maxTarget(cfg.plan())))
	if cfg.Model == "open" {
		need = uint64(cfg.MaxInFlight)
	}
	if limit, ok := fileLimit(); ok && limit < need+spareFiles {
		return fmt.Sprintf("WARNING: up to %d connections but only %d open files allowed; raise it with ulimit -n %d",
			need, limit, need+spareFiles)
	}
	return ""
}
