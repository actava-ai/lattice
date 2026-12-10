package main

import (
	"reflect"
	"testing"
)

func TestLatticeEnvHidesTokens(t *testing.T) {
	got := latticeEnv([]string{"PATH=/bin", "LATTICE_WEB_TOKEN=abc", "LATTICE_HOME=/h", "LATTICE_PEER_KEY=k", "LATTICEX=1"})
	if want := []string{"LATTICE_HOME=/h", "LATTICE_PEER_KEY=(set)", "LATTICE_WEB_TOKEN=(set)"}; !reflect.DeepEqual(got, want) {
		t.Errorf("%q", got)
	}
}
