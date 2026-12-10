package daytonax

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"time"
)

// volumeTimeout bounds the wait for a new volume to be ready.
const volumeTimeout = 2 * time.Minute

type volume struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Status string `json:"status"` // ready, deleting, deleted, error
}

// ensureVolume makes sure the bucket volume name exists and is ready,
// creating it when it is missing. lattice builds on bucket volumes: disk
// volumes are a flag most organizations lack.
func (c *Client) ensureVolume(ctx context.Context, name string) error {
	ctx, cancel := context.WithTimeout(ctx, volumeTimeout)
	defer cancel()
	get := func(v *volume) error {
		return c.call(ctx, request{method: http.MethodGet, url: "/volumes/" + url.PathEscape(name), out: v, retry: true})
	}
	var v volume
	err := get(&v)
	if statusOf(err) == http.StatusNotFound {
		err = c.call(ctx, request{method: http.MethodPost, url: "/volumes", body: map[string]string{"name": name, "type": "bucket"}, out: &v})
		if statusOf(err) == http.StatusConflict { // made by another process meanwhile
			err = get(&v)
		}
	}
	for err == nil {
		switch v.Status {
		case "ready":
			return nil
		case "error", "deleting", "deleted":
			return fmt.Errorf("volume %s is %s on Daytona: name another volume in the pool's section", name, v.Status)
		}
		if err = sleep(ctx, c.poll); err == nil {
			err = get(&v)
		}
	}
	return fmt.Errorf("volume %s: %w", name, err)
}
