package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/actava-ai/lattice/internal/pod"
)

// podPack is `lattice pod pack`: the hub's way to bring a tree of small
// files home from a bucket volume, reading them 64 at a time instead of
// one by one as tar does. Its output is what the shell lines
// `find | tar -czf - -T - | base64` gave, so the laptop reads it as before.
func podPack(args []string) error {
	return runPack(args, os.Stdout)
}

func runPack(args []string, out io.Writer) error {
	fs := cmdFlags("pod pack")
	maxFile := fs.Int64("max-file", 0, "leave out files of this many bytes or more (counted in whole KiB)")
	maxTotal := fs.Int64("max-total", 256<<20, "stop adding files past this many bytes in all")
	newer := fs.Int64("newer", 0, "only files changed after this Unix time")
	if err := fs.Parse(args); err != nil || fs.NArg() == 0 {
		return errors.New(podUsage)
	}
	o := pod.PackOpts{MaxFile: *maxFile, MaxTotal: *maxTotal}
	if *newer > 0 {
		o.Newer = time.Unix(*newer, 0)
	}
	bw := bufio.NewWriter(out)
	if _, err := pod.Pack(bw, fs.Args(), o); err != nil {
		return err
	}
	if err := bw.Flush(); err != nil {
		return fmt.Errorf("pack: %w", err)
	}
	return nil
}
