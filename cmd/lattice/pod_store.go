package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/actava-ai/lattice/internal/pod"
	"github.com/actava-ai/lattice/internal/pool"
)

// podStore is `lattice pod store`: run in a relay pool's hub, it serves the
// hub's /lattice to the pool's pods. Its token comes from the
// environment, never a flag, so it is not in the process list.
func podStore(args []string) error {
	fs := flag.NewFlagSet("pod store", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	listen := fs.String("listen", ":7070", "address to listen on")
	root := fs.String("root", pool.Root, "the folder to serve")
	if err := fs.Parse(args); err != nil || fs.NArg() > 0 {
		return errors.New(podUsage)
	}
	tok := os.Getenv(pool.StoreTokenEnv)
	if tok == "" {
		return fmt.Errorf("pod store: $%s is not set; the store refuses to run without a token", pool.StoreTokenEnv)
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()
	log := slog.New(slog.NewTextHandler(os.Stderr, nil)).With("component", "store")
	return serveStore(ctx, *listen, *root, tok, log)
}

// serveStore serves the store at addr until ctx ends.
func serveStore(ctx context.Context, addr, root, tok string, log *slog.Logger) error {
	s, err := pod.NewStore(root, tok, log)
	if err != nil {
		return err
	}
	defer s.Close()
	var lc net.ListenConfig
	ln, err := lc.Listen(ctx, "tcp", addr)
	if err != nil {
		return fmt.Errorf("pod store: %w", err)
	}
	srv := &http.Server{Handler: s.Handler(), ReadHeaderTimeout: 30 * time.Second}
	go func() {
		<-ctx.Done()
		sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		_ = srv.Shutdown(sctx) // the process is ending; a slow client is cut off
	}()
	log.Info("store serving", "addr", ln.Addr().String(), "root", root, "id", s.ID())
	if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("pod store: %w", err)
	}
	return nil
}
