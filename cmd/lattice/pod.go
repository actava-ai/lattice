package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/actava-ai/lattice/internal/findings"
	"github.com/actava-ai/lattice/internal/pod"
	"github.com/actava-ai/lattice/internal/pool"
	"github.com/actava-ai/lattice/internal/status"
)

const podUsage = `usage (inside a pool sandbox):
  lattice pod run                        supervise the agents in $LATTICE_POD_SPEC (the sandbox's entrypoint)
  lattice pod end                        end this sandbox after pod run, where the provider needs it (run by
                                       the sandbox's command; does nothing elsewhere)
  lattice pod mail [--from NAME] <to> <text...>
                                       mail another pool agent through the shared volume
  lattice pod discover [--importance high] [--evidence PATH] [--kind result|blocker] [--replaces ID] <headline...>
                                       record a finding (high: the user must act on it now; blocker: what
                                       stops you; --replaces ID: the corrected version of one of your own
                                       findings); prints the new finding's id
  lattice pod retract ID <reason...>     withdraw one of your own findings (a new record; nothing is deleted)
  lattice pod board [--all] [--history ID]
                                       the findings board as your peers setting lets you see it: the open
                                       findings (--all: the replaced and withdrawn too, with why;
                                       --history ID: one finding's replacements and retractions)
  lattice pod start                      start the agents in the JSON array on stdin (a worker pod's inbox)
  lattice pod meter                      read claude -p --output-format stream-json on stdin, print a line
                                       per step and record its cost for the pod
  lattice pod gather '<glob>'            print every matching file on the volume with its path, 64 read
                                       at a time (cold reads one by one take about 220 ms each)
  lattice pod pack [--max-file BYTES] [--max-total BYTES] [--newer UNIXTIME] <path>...
                                       the regular files under the paths as a gzipped tar in base64, read
                                       64 at a time (the hub runs it to bring results home)
  lattice pod index                      every agent's status on the volume, as JSON (the hub runs it)
  lattice pod feed <scope> [N] [--known -]
                                       every finding (or the newest N) of a campaign or pool, as JSON
                                       (the hub runs it); --known -: only those whose id is not a line on stdin
  lattice pod pending                    agents with unread mail (the hub runs it)
  lattice pod store [--listen :7070] [--root /lattice]
                                       serve this hub's files to the pool's pods, on a pool with no shared
                                       volume (the hub runs it; its token is $LATTICE_STORE_TOKEN)
  lattice pod sync                       push what this pod wrote to the hub's store, then pull what others
                                       wrote (the laptop runs it to refresh a pod on such a pool)`

var podCmds = map[string]func(args []string) error{
	"run":      podRun,
	"end":      podEnd,
	"mail":     podMail,
	"index":    podIndex,
	"start":    podStart,
	"meter":    podMeter,
	"discover": podDiscover,
	"retract":  podRetract,
	"board":    podBoard,
	"feed":     podFeed,
	"gather":   podGather,
	"pack":     podPack,
	"pending":  podPending,
	"store":    podStore,
	"sync":     podSync,
}

// cmdPod is the in-sandbox side of a pool; the laptop never runs
// it on itself.
func cmdPod(args []string) error {
	if len(args) == 0 || podCmds[args[0]] == nil {
		return errors.New(podUsage)
	}
	return podCmds[args[0]](args[1:])
}

func podRun(args []string) error {
	if len(args) > 0 {
		return errors.New(podUsage)
	}
	var spec pool.Spec
	if err := json.Unmarshal([]byte(os.Getenv(pool.SpecEnv)), &spec); err != nil {
		return fmt.Errorf("pod: $%s: %w", pool.SpecEnv, err)
	}
	if err := relayAsRoot(spec, os.Geteuid()); err != nil {
		return err
	}
	if spec.Store != nil {
		// The spec holds the store's token: agents inherit this
		// process's environment, and need no token (the pod pushes for them).
		_ = os.Unsetenv(pool.SpecEnv) // cannot fail for a valid name
	}
	as, chown, _, err := pod.AsUser(pool.AgentUser)
	if err != nil {
		return err
	}
	owner, err := pod.AgentOwner(pool.AgentUser)
	if err != nil {
		return err
	}
	sockDir := pool.PodLocal
	if err := os.MkdirAll(sockDir, 0o700); err != nil {
		return fmt.Errorf("pod: make %s: %w", sockDir, err)
	}
	if chown != nil {
		if err := chown(sockDir); err != nil {
			return fmt.Errorf("pod: chown %s: %w", sockDir, err)
		}
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()
	log := slog.New(slog.NewTextHandler(os.Stderr, nil)).With("component", "pod", "sandbox", spec.Sandbox)
	p := &pod.Pod{Spec: spec, Root: pool.Root, Local: pool.PodLocal, Tmux: pod.Tmux{Socket: pool.Socket, As: as}, Chown: chown, Owner: owner, Log: log, Sets: status.Load(os.TempDir())}
	log.Info("pod start", "agents", len(spec.Agents))
	err = p.Run(ctx)
	log.Info("pod end", "err", err)
	return err
}

func podMail(args []string) error {
	fs := cmdFlags("pod mail")
	from := fs.String("from", os.Getenv("LATTICE_POOL_AGENT"), "sender's name")
	if err := fs.Parse(args); err != nil || fs.NArg() < 2 {
		return errors.New(podUsage)
	}
	if *from == "" {
		*from = "user"
	}
	root := os.Getenv("LATTICE_POOL_ROOT")
	if root == "" {
		root = pool.Root
	}
	_, err := pod.Send(root, *from, fs.Arg(0), strings.Join(fs.Args()[1:], " "), time.Now().UTC())
	return err
}

func podIndex(args []string) error {
	if len(args) > 0 {
		return errors.New(podUsage)
	}
	r, err := pod.Index(pool.Root)
	if err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(r)
}

func podPending(args []string) error {
	if len(args) > 0 {
		return errors.New(podUsage)
	}
	names, err := pod.Pending(pool.Root)
	if err != nil {
		return err
	}
	for _, n := range names {
		fmt.Println(n)
	}
	return nil
}

func podStart(args []string) error {
	if len(args) > 0 {
		return errors.New(podUsage)
	}
	var agents []pool.Agent
	if err := json.NewDecoder(os.Stdin).Decode(&agents); err != nil {
		return fmt.Errorf("pod start: agents on stdin: %w", err)
	}
	return pod.Enqueue(pool.PodLocal, agents, time.Now())
}

// podMeter exits like the run it read: 1 when the result was an error or
// never came, so a unit's exit code says whether its agent finished.
func podMeter(args []string) error {
	if len(args) > 0 {
		return errors.New(podUsage)
	}
	res, err := pod.Meter(os.Stdin, os.Stdout, os.Getenv("LATTICE_SPEND_FILE"))
	if err != nil {
		return err
	}
	if !res.Seen || res.IsError {
		if res.Said != "" { // the last line a unit leaves: its account's limit, if that was it
			return fmt.Errorf("the agent did not finish cleanly: %s", res.Said)
		}
		return errors.New("the agent did not finish cleanly")
	}
	return nil
}

func podDiscover(args []string) error { return runDiscover(args, os.Stdout) }

// podWho is the caller's identity for ownership: its unit, else its pool agent
// (what findings.Finding.Who compares).
func podWho() string {
	if u := os.Getenv("LATTICE_UNIT"); u != "" {
		return u
	}
	return os.Getenv("LATTICE_POOL_AGENT")
}

func podVolume() string {
	if r := os.Getenv("LATTICE_POOL_ROOT"); r != "" {
		return r
	}
	return pool.Root
}

// whoRecords is scope's records written by who (a unit, else a pool agent),
// read without the other units' files: only those whose agent part can be
// who's are read, which keeps `lattice pod discover` and `retract` cheap on a
// volume where every read is cold; the filter on Who is then exact.
func whoRecords(root, scope, who string) ([]pool.Discovery, error) {
	camp := os.Getenv("LATTICE_CAMPAIGN")
	recs, err := pod.FeedWhere(root, scope, func(id string) bool {
		agent := pod.AgentOfID(id)
		if camp != "" { // <campaign>-<unit>-<attempt>
			return strings.HasPrefix(agent, camp+"-"+who+"-")
		}
		return agent == who || agent == os.Getenv("LATTICE_POOL_AGENT") // a pool agent's own name
	})
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(recs, func(d pool.Discovery) bool { return findings.WhoOf(d) != who }), nil
}

// ownTarget resolves ref, a short or a full id as the board shows or the
// feed names it, to the full id of a finding, and refuses one that is not
// the caller's; verb prefixes the refusal ("retract", "discover --replaces").
// A full id is read as it is; a short id reads only its unit's records.
func ownTarget(root, scope, ref, verb string) (string, error) {
	id := strings.TrimSpace(ref)
	if i := strings.LastIndex(id, "/"); i > 0 {
		recs, err := whoRecords(root, scope, id[:i])
		if err != nil {
			return "", fmt.Errorf("%s: %w", verb, err)
		}
		if id, err = findings.Resolve(recs, id); err != nil {
			return "", fmt.Errorf("%s: %w", verb, err)
		}
	}
	t, err := pod.Record(root, scope, id)
	if errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("%s: no finding %s", verb, ref)
	}
	if err != nil {
		return "", fmt.Errorf("%s: %w", verb, err)
	}
	if t.Action == "retract" || t.Action == "dismiss" || t.Action == "restore" { // a replace record is itself a finding
		return "", fmt.Errorf("%s: %s is a change record, not a finding", verb, ref)
	}
	who := t.Unit
	if who == "" {
		who = t.Agent
	}
	if me := podWho(); me == "" || who != me {
		return "", fmt.Errorf("%s: %s is %s's, not yours", verb, ref, who)
	}
	return id, nil
}

func podScope() string {
	if c := os.Getenv("LATTICE_CAMPAIGN"); c != "" {
		return c
	}
	return os.Getenv("LATTICE_POOL")
}

func runDiscover(args []string, out io.Writer) error {
	fs := cmdFlags("pod discover")
	imp := fs.String("importance", "normal", "high: the user must act on it now (★, leads Findings); rare")
	ev := fs.String("evidence", "", "a file on the volume that backs it")
	kind := fs.String("kind", "result", "result (default) or blocker: what stops you, resolved by whoever lifts it")
	repl := fs.String("replaces", "", "the id of one of your own findings this one corrects")
	if err := fs.Parse(args); err != nil || fs.NArg() == 0 {
		return errors.New(podUsage)
	}
	if *kind != "result" && *kind != "blocker" {
		return fmt.Errorf("discover: unknown --kind %q (result or blocker)\n%s", *kind, podUsage)
	}
	root := podVolume()
	d := pool.Discovery{
		At: time.Now().UTC(), Agent: os.Getenv("LATTICE_POOL_AGENT"), Pool: os.Getenv("LATTICE_POOL"),
		Campaign: os.Getenv("LATTICE_CAMPAIGN"), Unit: os.Getenv("LATTICE_UNIT"),
		Importance: *imp, Headline: strings.Join(fs.Args(), " "), Evidence: pod.SharedPath(*ev),
	}
	if *kind == "blocker" {
		d.Kind = *kind
	}
	if *repl != "" {
		id, err := ownTarget(root, podScope(), *repl, "discover --replaces")
		if err != nil {
			return err
		}
		d.Action, d.Target = "replace", id
	}
	path, err := pod.Discover(root, d)
	if err != nil {
		return err
	}
	return printShort(out, root, podScope(), strings.TrimSuffix(filepath.Base(path), ".json"))
}

// podRetract withdraws one of the caller's own findings by appending a
// retract record; nothing is deleted.
func podRetract(args []string) error {
	if len(args) < 2 || strings.TrimSpace(strings.Join(args[1:], " ")) == "" {
		return errors.New(podUsage)
	}
	root := podVolume()
	id, err := ownTarget(root, podScope(), args[0], "retract")
	if err != nil {
		return err
	}
	_, err = pod.Discover(root, pool.Discovery{
		At: time.Now().UTC(), Agent: os.Getenv("LATTICE_POOL_AGENT"), Pool: os.Getenv("LATTICE_POOL"),
		Campaign: os.Getenv("LATTICE_CAMPAIGN"), Unit: os.Getenv("LATTICE_UNIT"),
		Importance: "normal", Action: "retract", Target: id, Reason: strings.Join(args[1:], " "),
	})
	return err
}

// printShort prints the short id of the record just written (full id id),
// which only the feed can say: the ordinal counts the caller's earlier
// findings, so only its own records are read. The record is already written,
// so a read that fails prints the full id and warns, instead of failing and
// inviting a second discover.
func printShort(out io.Writer, root, scope, id string) error {
	recs, err := whoRecords(root, scope, podWho())
	short := findings.ShortIDs(recs)[id]
	if err != nil || short == "" {
		slog.Warn("short id not read back", "component", "pod", "id", id, "err", err)
		short = id
	}
	_, err = fmt.Fprintln(out, short)
	return err
}

func podFeed(args []string) error {
	known := map[string]bool(nil)
	if i := slices.Index(args, "--known"); i >= 0 {
		if i+1 >= len(args) || args[i+1] != "-" {
			return errors.New(podUsage)
		}
		args = slices.Delete(slices.Clone(args), i, i+2)
		var err error
		if known, err = readKnownIDs(os.Stdin); err != nil {
			return err
		}
	}
	if len(args) == 0 || len(args) > 2 {
		return errors.New(podUsage)
	}
	n := 0 // every record
	if len(args) == 2 {
		v, err := strconv.Atoi(args[1])
		if err != nil || v < 0 {
			return errors.New(podUsage)
		}
		n = v
	}
	ds, err := pod.FeedUnknown(pool.Root, args[0], n, known)
	if err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(ds)
}

// readKnownIDs reads one finding id per line.
func readKnownIDs(r io.Reader) (map[string]bool, error) {
	known := map[string]bool{}
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		if id := strings.TrimSpace(sc.Text()); id != "" {
			known[id] = true
		}
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("feed: read known ids: %w", err)
	}
	return known, nil
}

func podGather(args []string) error {
	if len(args) != 1 {
		return errors.New(podUsage)
	}
	_, err := pod.Gather(args[0], os.Stdout, pod.GatherParallel)
	return err
}
