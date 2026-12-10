package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/actava-ai/lattice/internal/pool"
)

// podEndTries and podEndWait bound `lattice pod end`: a few tries, each
// short, so a pod's sandbox is not held up ending.
const (
	podEndTries = 3
	podEndWait  = 20 * time.Second
)

// podEndBackoff is the wait before a second try, doubled before a third;
// tests shorten it.
var podEndBackoff = time.Second

// podEnd is the end hook a pod's command runs after `lattice pod run`,
// however that ended: with pool.PodEndURLEnv and
// pool.PodEndTokenEnv set (Daytona), it sends DELETE to the URL with the
// token as its bearer, so the sandbox ends with its pod; with either unset
// (Modal, whose sandbox ends with its command) it does nothing. It never
// prints the token.
func podEnd(args []string) error {
	if len(args) > 0 {
		return errors.New(podUsage)
	}
	u, tok := os.Getenv(pool.PodEndURLEnv), os.Getenv(pool.PodEndTokenEnv)
	if u == "" || tok == "" {
		return nil
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return sendPodEnd(ctx, http.DefaultClient, u, tok)
}

// sendPodEnd sends the end hook's DELETE, trying again on a network error
// or a 5xx or 429; a 404 is a sandbox already gone.
func sendPodEnd(ctx context.Context, hc *http.Client, u, tok string) error {
	var last error
	for try := range podEndTries {
		if try > 0 {
			select {
			case <-ctx.Done():
				return fmt.Errorf("pod end: %w", ctx.Err())
			case <-time.After(time.Duration(try) * podEndBackoff):
			}
		}
		code, err := podEndOnce(ctx, hc, u, tok)
		switch {
		case err != nil:
			last = err
		case code/100 == 2 || code == http.StatusNotFound:
			return nil
		case code >= 500 || code == http.StatusTooManyRequests:
			last = fmt.Errorf("pod end: the provider answered %d", code)
		default:
			return fmt.Errorf("pod end: the provider answered %d", code)
		}
	}
	return last
}

func podEndOnce(ctx context.Context, hc *http.Client, u, tok string) (int, error) {
	ctx, cancel := context.WithTimeout(ctx, podEndWait)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, u, nil)
	if err != nil {
		return 0, fmt.Errorf("pod end: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	resp, err := hc.Do(req)
	if err != nil {
		return 0, fmt.Errorf("pod end: %w", err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16)) // drained so the connection is reused; the answer is not needed
	return resp.StatusCode, nil
}
