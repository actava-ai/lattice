//go:build !linux && !darwin

package pod

import (
	"context"

	"github.com/actava-ai/lattice/internal/pool"
)

// NewGauge on a system lattice does not read: limitMiB as the limit, no use
// and no process trees, so admission falls back to slot counts.
func NewGauge(limitMiB int) Gauge {
	return Gauge{
		Mem:   func(context.Context) (pool.Mem, error) { return pool.Mem{LimitMiB: limitMiB}, nil },
		Procs: func(context.Context) (map[int]procInfo, error) { return map[int]procInfo{}, nil },
	}
}
