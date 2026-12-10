package pool

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"path"
	"strings"
	"time"
)

// Root is where the shared volume is mounted in every sandbox. A
// Modal Volume is last-writer-wins per file, so every path below has one
// writer: a pod writes only its own agents' files, the laptop only data,
// specs and the binary, and a message is a file of its own.
const Root = "/lattice"

// Socket is the in-sandbox tmux socket. The pod (root) and its agents (the
// agent user) share it by path, so `tmux -S` from an exec reaches them.
const Socket = PodLocal + "/tmux.sock"

// AgentUser is the unprivileged user agents run as: Claude refuses
// bypassPermissions as root.
const AgentUser = "agent"

// Bin is the lattice binary the pods run, one per version, uploaded once by
// `lattice pool up` so a new sandbox doesn't copy it from the laptop.
func Bin(version string) string { return path.Join(Root, "bin", "lattice-"+version) }

// PodPaths are one pod's two status files: every agent it runs, in one
// record, written by that pod alone, alternately to each, so a reader
// that lands on a torn write still has the other (S4: a renamed file was
// sometimes missing from a read). One record per sandbox, not per agent,
// keeps the volume's write rate at the number of sandboxes.
func PodPaths(box string) [2]string {
	dir := path.Join(Root, "pods")
	return [2]string{path.Join(dir, box+".0.json"), path.Join(dir, box+".1.json")}
}

// UnitsFile is campaign's units.json: each unit's latest attempt and
// whether it ended done, written by the laptop alone.
func UnitsFile(campaign string) string { return path.Join(Root, "runs", campaign, "units.json") }

// FeedDir holds the discoveries of one campaign or pool, one file each.
func FeedDir(scope string) string { return path.Join(Root, "feed", scope) }

// Local paths inside a sandbox, off the volume: nothing may hold a file
// open on the volume, or it cannot be reloaded.
const (
	PodLocal = "/tmp/lattice-pod"
	Inbox    = PodLocal + "/inbox" // assignments from the laptop, one JSON file each
	SpendDir = PodLocal + "/spend" // one file per agent: its spend so far in USD
)

// MailDir is an agent's inbox: one file per message, deleted by the
// receiving pod after delivery.
func MailDir(agent string) string { return path.Join(Root, "mail", agent) }

// UnitDir is a campaign unit's own directory for findings and evidence.
func UnitDir(campaign, unit string) string { return path.Join(Root, "runs", campaign, "units", unit) }

// LocalUnits holds campaign units' own folders off the volume, one per
// unit, when the volume cannot rename: the pod mirrors each to
// its UnitDir.
const LocalUnits = "/home/" + AgentUser + "/units"

// LocalUnitPath is where volPath, a file in a unit's folder on the volume
// (under UnitDir), sits in the unit's local folder under LocalUnits; false
// when volPath is not in a unit's folder.
func LocalUnitPath(volPath string) (string, bool) {
	rest, ok := strings.CutPrefix(path.Clean(volPath), path.Join(Root, "runs")+"/")
	if !ok {
		return "", false
	}
	parts := strings.SplitN(rest, "/", 4) // <campaign>/units/<unit>/<file>
	if len(parts) < 4 || parts[1] != "units" || parts[2] == "" {
		return "", false
	}
	return path.Join(LocalUnits, parts[2], parts[3]), true
}

// WorkDir is the agent's working directory when its spec names none.
func WorkDir(agent string) string { return path.Join("/home", AgentUser, "work", agent) }

// MsgName is a message file name that sorts by time and never collides:
// <unix nanos>-<from>-<8 hex>.json.
func MsgName(from string, at time.Time) string {
	var b [4]byte
	_, _ = rand.Read(b[:]) // crypto/rand.Read never fails on supported platforms
	return fmt.Sprintf("%019d-%s-%s.json", at.UnixNano(), from, hex.EncodeToString(b[:]))
}

// FeedName is a discovery's file name: newest sorts last.
func FeedName(agent string, at time.Time) string {
	return fmt.Sprintf("%019d-%s.json", at.UnixNano(), agent)
}
