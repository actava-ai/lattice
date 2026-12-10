package main

// What only the laptop writes for a campaign: the units file the
// findings board folds with, and the laptop's own change records. Both
// campaign pools publish them with each sync, Modal-only campaigns too.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"

	"github.com/actava-ai/lattice/internal/pool"
	"github.com/actava-ai/lattice/internal/poolctl"
)

// laptopAgent is the agent name of the laptop's change records.
const laptopAgent = "lattice"

func newCampaignPool(c *poolctl.Ctl, id, bin string) *campaignPool {
	return &campaignPool{c: c, id: id, bin: bin, root: localRoot(id), pushed: map[string]fileSig{},
		putFile: c.PutAtomic,
		putNew:  c.PutTreeNew}
}

// Publish puts units, and the change records not yet there, on the volume.
// A failed upload is tried again at the next sync.
func (p *campaignPool) Publish(ctx context.Context, units []byte, records bool) error {
	var errs []error
	if !bytes.Equal(units, p.units) {
		if err := p.putFile(ctx, units, pool.UnitsFile(p.id)); err != nil {
			errs = append(errs, fmt.Errorf("publish units: %w", err))
		} else {
			p.units = bytes.Clone(units)
		}
	}
	if records {
		if err := p.publishRecords(ctx); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// publishRecords puts the laptop's change records in the campaign's local
// feed dir on the volume, each once.
func (p *campaignPool) publishRecords(ctx context.Context) error {
	dir := filepath.Join(p.root, rel(pool.FeedDir(p.id)))
	entries, _ := os.ReadDir(dir) // no feed dir yet: nothing to publish
	var files []string
	sigs := map[string]fileSig{}
	for _, e := range entries {
		_, agent, _ := strings.Cut(strings.TrimSuffix(e.Name(), ".json"), "-")
		info, err := e.Info()
		if err != nil || agent != laptopAgent {
			continue
		}
		r, _ := filepath.Rel(p.root, filepath.Join(dir, e.Name())) // both under root: cannot fail
		if s := (fileSig{info.Size(), info.ModTime()}); p.pushed[r] != s {
			files, sigs[r] = append(files, r), s
		}
	}
	if len(files) == 0 {
		return nil
	}
	tgz, err := tgzFiles(p.root, files)
	if err != nil {
		return fmt.Errorf("publish records: %w", err)
	}
	if err := p.putNew(ctx, tgz, pool.Root); err != nil {
		return fmt.Errorf("publish records: %w", err)
	}
	maps.Copy(p.pushed, sigs)
	return nil
}
