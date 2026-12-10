//go:build darwin

package pod

import (
	"os"
	"testing"
)

// The Mac's gauge reads its RAM, what is in use, and this process's tree.
func TestDarwinGaugeReadsTheMac(t *testing.T) {
	g := NewGauge(0)
	m, trees, err := g.Read(t.Context(), map[string]int{"me": os.Getpid()})
	if err != nil {
		t.Fatal(err)
	}
	if m.LimitMiB < 1024 || m.UsedMiB <= 0 || m.UsedMiB > m.LimitMiB {
		t.Errorf("memory %+v", m)
	}
	if trees["me"].MiB <= 0 {
		t.Errorf("this process's tree reads %d MiB", trees["me"].MiB)
	}
	t.Logf("RAM %d MiB, used %d, pressure %v; this test %d MiB", m.LimitMiB, m.UsedMiB, m.Pressure, trees["me"].MiB)
}
