package modalx

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Hub reloads. Modal refuses to reload a sandbox's volume
// while a file on it is open ("open files preventing the operation"), and
// reloads that overlapped, the runner's beside a results loop's, failed a
// whole round of a campaign. So reloads of one hub in this process take
// turns, a caller whose turn comes after another's reload began after it
// asked uses that one, and a refusal is tried again.

// reloadTries is how many times a refused reload is tried; reloadWait is
// the wait before the second try, doubled before each one after.
const reloadTries = 3

var reloadWait = 5 * time.Second

// hubGates holds one gate a hub, by sandbox id.
var hubGates sync.Map

// hubGate is one hub's turn (a channel, so a wait for it ends with its
// context) and the reloads it has seen.
type hubGate struct {
	turn  chan struct{}
	begun atomic.Int64 // reloads begun, numbered from 1
	good  int64        // the number of the last reload that succeeded; read and set in turn
}

func gateOf(id string) *hubGate {
	g, _ := hubGates.LoadOrStore(id, &hubGate{turn: make(chan struct{}, 1)})
	return g.(*hubGate)
}

// gatedReload runs reload for hub id in its turn, unless a reload begun
// after this call succeeded meanwhile: that one sees everything this one
// would. A refusal over open files is tried again, reloadTries times in
// all; any other error returns at once.
func gatedReload(ctx context.Context, id string, reload func(context.Context) error) error {
	g := gateOf(id)
	asked := g.begun.Load()
	select {
	case g.turn <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	defer func() { <-g.turn }()
	if g.good > asked {
		return nil
	}
	n := g.begun.Add(1)
	wait := reloadWait
	var err error
	for try := 1; ; try++ {
		if err = reload(ctx); err == nil {
			g.good = n
			return nil
		}
		if try == reloadTries || !strings.Contains(err.Error(), "open files") {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(wait):
		}
		wait *= 2
	}
}
