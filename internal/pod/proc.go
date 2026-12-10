package pod

// Reading a Linux /proc (gauge_linux.go), kept free of a build tag so a
// test reads a fake one on any system.

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// readProcs reads every process under dir (a /proc): its parent, resident
// memory and name from status, and its CPU time from stat.
func readProcs(dir string) (map[int]procInfo, error) {
	dirs, err := filepath.Glob(filepath.Join(dir, "[0-9]*"))
	if err != nil {
		return nil, fmt.Errorf("gauge: %w", err)
	}
	out := make(map[int]procInfo, len(dirs))
	for _, d := range dirs {
		pid, err := strconv.Atoi(filepath.Base(d))
		if err != nil {
			continue
		}
		b, err := os.ReadFile(filepath.Join(d, "status"))
		if err != nil {
			continue // it ended
		}
		var p procInfo
		for line := range strings.SplitSeq(string(b), "\n") {
			k, v, _ := strings.Cut(line, ":")
			switch k {
			case "Name":
				p.comm = strings.TrimSpace(v)
			case "PPid":
				p.ppid, _ = strconv.Atoi(strings.TrimSpace(v))
			case "VmRSS":
				p.rssKB, _ = strconv.Atoi(strings.Fields(v + " 0")[0])
			}
		}
		if st, err := os.ReadFile(filepath.Join(d, "stat")); err == nil {
			p.ticks = statTicks(st)
		}
		out[pid] = p
	}
	return out, nil
}

// statTicks is the user and system CPU time in a /proc/<pid>/stat line,
// fields 14 and 15, counted after the name in parentheses, which may hold
// spaces; 0 when the line is cut short.
func statTicks(stat []byte) int64 {
	i := bytes.LastIndexByte(stat, ')')
	if i < 0 {
		return 0
	}
	f := strings.Fields(string(stat[i+1:])) // f[0] is field 3, the state
	if len(f) < 13 {
		return 0
	}
	user, _ := strconv.ParseInt(f[11], 10, 64)
	sys, _ := strconv.ParseInt(f[12], 10, 64)
	return user + sys
}

// readCmdline is a process's command line under dir, its arguments
// joined by spaces; "" when it ended or has none (a kernel thread).
func readCmdline(dir string, pid int) string {
	b, err := os.ReadFile(filepath.Join(dir, strconv.Itoa(pid), "cmdline"))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(bytes.ReplaceAll(b, []byte{0}, []byte{' '})))
}
