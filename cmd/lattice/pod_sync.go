package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/actava-ai/lattice/internal/pod"
	"github.com/actava-ai/lattice/internal/pool"
)

// podSync is `lattice pod sync`: in a pod of a relay pool, push what this
// pod wrote to the hub's store, then pull what others wrote.
// It is how the laptop refreshes such a pod. It fails, with the reason,
// when the store cannot be reached.
func podSync(args []string) error {
	if len(args) > 0 {
		return errors.New(podUsage)
	}
	owner, err := pod.AgentOwner(pool.AgentUser)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()
	log := slog.New(slog.NewTextHandler(os.Stderr, nil)).With("component", "sync")
	return runPodSync(ctx, podVolume(), pool.PodLocal, owner, log)
}

func runPodSync(ctx context.Context, root, local string, owner *pod.Owner, log *slog.Logger) error {
	r, err := pod.OpenRelay(root, local, owner, log)
	if err != nil {
		return err
	}
	pushed, pulled, err := r.Sync(ctx)
	if err != nil {
		return fmt.Errorf("pod sync: %w", err)
	}
	fmt.Printf("pushed %d, pulled %d\n", pushed, pulled)
	return nil
}

// relayAsRoot refuses a pod on a relay pool that is not root: its agents
// would share its user and could read the store's token in its sync state.
func relayAsRoot(spec pool.Spec, euid int) error {
	if spec.Traits().Relay && spec.Store != nil && euid != 0 {
		return errors.New("pod: a pool without a shared volume runs its pod as root, so agents (another user) cannot read the store's token; this pod is not root")
	}
	return nil
}
