package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/actava-ai/lattice/internal/campaign"
	"github.com/actava-ai/lattice/internal/pool"
)

// hubStore is what restoring a campaign onto a new hub needs of its pool.
type hubStore interface {
	HasDir(ctx context.Context, dir string) (bool, error)
	PutTreeNew(ctx context.Context, tgz []byte, dir string) error
}

// restoreOnHub puts campaign id's results and findings that came home back
// on its pool's hub when the hub's store lacks them: on a pool without a
// shared volume (E2B) the hub's disk is the only shared copy, and a hub
// started anew (a resume after E2B Hobby's hour) starts empty, so units
// with needs on the earlier hour's units would gather nothing.
// It returns how many files it put back; nothing came home, nothing to do.
func restoreOnHub(ctx context.Context, h hubStore, home, id string) (int, error) {
	results := campaign.ResultsDir(home, id)
	units, err := unitFiles(results)
	if err != nil || len(units) == 0 {
		return 0, err
	}
	dir := path.Dir(pool.UnitDir(id, "x"))
	if has, err := h.HasDir(ctx, dir); err != nil || has {
		return 0, err
	}
	tgz, err := tgzFiles(results, units)
	if err != nil {
		return 0, err
	}
	if err := h.PutTreeNew(ctx, tgz, dir); err != nil {
		return 0, err
	}
	n := len(units)
	feed, k, err := feedTgz(id, campaign.KeptFeed(home, id))
	if err != nil || k == 0 {
		return n, err
	}
	if err := h.PutTreeNew(ctx, feed, pool.Root); err != nil {
		return n, fmt.Errorf("restore findings: %w", err)
	}
	return n + k, nil
}

// unitFiles are the files under results that belong to a unit (those in a
// unit's folder), relative to results: REPORT.md and the like are the
// laptop's own.
func unitFiles(results string) ([]string, error) {
	var out []string
	err := filepath.WalkDir(results, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(results, p) // under results: cannot fail
		if d.Type().IsRegular() && strings.Contains(filepath.ToSlash(rel), "/") {
			out = append(out, rel)
		}
		return nil
	})
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("restore results: %w", err)
	}
	return out, nil
}

// feedTgz is the kept findings as the feed's record files, relative to
// /lattice.
func feedTgz(id string, ds []pool.Discovery) ([]byte, int, error) {
	if len(ds) == 0 {
		return nil, 0, nil
	}
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(zw)
	dir := strings.TrimPrefix(pool.FeedDir(id), pool.Root+"/")
	for _, d := range ds {
		b, err := json.Marshal(d)
		if err != nil {
			return nil, 0, fmt.Errorf("restore findings: %w", err)
		}
		hdr := &tar.Header{Name: path.Join(dir, d.ID+".json"), Mode: 0o644, Size: int64(len(b)), ModTime: d.At}
		if err := tw.WriteHeader(hdr); err != nil {
			return nil, 0, fmt.Errorf("restore findings: %w", err)
		}
		if _, err := tw.Write(b); err != nil {
			return nil, 0, fmt.Errorf("restore findings: %w", err)
		}
	}
	if err := tw.Close(); err != nil {
		return nil, 0, fmt.Errorf("restore findings: %w", err)
	}
	if err := zw.Close(); err != nil {
		return nil, 0, fmt.Errorf("restore findings: %w", err)
	}
	return buf.Bytes(), len(ds), nil
}
