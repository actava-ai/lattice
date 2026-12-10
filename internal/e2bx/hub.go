package e2bx

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/actava-ai/lattice/internal/pool"
)

// StorePort is the port the hub's store listens on; pods reach it at
// https://<port>-<hub id>.<domain>.
const StorePort = 7070

// TrafficHeader carries a sandbox's traffic token to its public URL: E2B
// makes new projects' URLs private.
const TrafficHeader = "e2b-traffic-access-token"

// hubTokenFile keeps the store's token in the hub, root's alone, so a
// laptop that lost its hub.json can read it back.
const hubTokenFile = "/root/.lattice/store-token"

// hubState is ~/.lattice/pools/<pool>/hub.json (0600): the hub's store
// token, made by the laptop, and its traffic token, which E2B gives only
// at create (and on a connect).
type hubState struct {
	ID      string `json:"id"`
	Token   string `json:"store_token"`
	Traffic string `json:"traffic_token,omitempty"`
	Domain  string `json:"domain,omitempty"`
}

func (p *Pool) hubPath() string { return filepath.Join(p.dir, "hub.json") }

func (p *Pool) loadHub() hubState {
	var st hubState
	b, err := os.ReadFile(p.hubPath())
	if err != nil {
		return st // none yet, or unreadable: a hub found is read back from itself
	}
	_ = json.Unmarshal(b, &st) // a broken file reads as none, as above
	return st
}

func (p *Pool) saveHub(st hubState) error {
	b, err := json.Marshal(st)
	if err != nil {
		return fmt.Errorf("pool %s: hub state: %w", p.Cfg.Name, err)
	}
	return writePrivate(p.hubPath(), b, "pool "+p.Cfg.Name+": save the hub's state")
}

// storeURL is the store's public URL in hub id on domain.
func storeURL(id, domain string) string {
	if domain == "" {
		domain = DefaultDomain
	}
	return fmt.Sprintf("https://%d-%s.%s", StorePort, id, domain)
}

// store is how a pod reaches the pool's store: through the hub's public
// URL, with its traffic token and the store's own.
func (st hubState) store() *pool.StoreRef {
	ref := &pool.StoreRef{URL: storeURL(st.ID, st.Domain), Token: st.Token}
	if st.Traffic != "" {
		ref.Headers = map[string]string{TrafficHeader: st.Traffic}
	}
	return ref
}

// Hub returns the pool's hub, starting one when none runs. A hub found
// running whose state this laptop lacks is read back: its traffic token
// by a connect, its store token from the file it keeps.
func (p *Pool) Hub(ctx context.Context) (string, error) {
	st, err := p.hub(ctx)
	return st.ID, err
}

// knownHub is the hub this process last found or started, else Hub's:
// pods start by the dozen, and the list API is rate limited.
func (p *Pool) knownHub(ctx context.Context) (hubState, error) {
	p.hubMu.Lock()
	st := p.hubNow
	p.hubMu.Unlock()
	if st.ID != "" {
		return st, nil
	}
	return p.hub(ctx)
}

func (p *Pool) hub(ctx context.Context) (hubState, error) {
	p.hubMu.Lock()
	defer p.hubMu.Unlock()
	st, err := p.findHub(ctx)
	if err == nil {
		p.hubNow = st
	}
	return st, err
}

// findHub is the running hub, read back or started when need be.
func (p *Pool) findHub(ctx context.Context) (hubState, error) {
	hubs, err := p.c.listSandboxes(ctx, map[string]string{MetaPool: p.Cfg.Name, MetaRole: "hub"})
	if err != nil {
		return hubState{}, fmt.Errorf("pool %s: %w", p.Cfg.Name, err)
	}
	p.note(hubs)
	st := p.loadHub()
	for _, h := range hubs {
		if h.SandboxID == st.ID && st.Token != "" {
			// A hub killed a moment ago is listed a while yet: gone, it is
			// passed over like any hub that cannot be read back.
			if err := p.rememberHub(ctx, st); statusOf(err) != http.StatusNotFound {
				return st, err
			}
		}
	}
	for _, h := range hubs {
		if got, err := p.readBack(ctx, h); err == nil {
			return got, nil
		}
	}
	return p.startHub(ctx)
}

// rememberHub keeps what this process knows of the hub st names: its
// traffic token from st, and its envd token, which a list does not give,
// from a read of it.
func (p *Pool) rememberHub(ctx context.Context, st hubState) error {
	p.mu.Lock()
	b, ok := p.boxes[st.ID]
	known := ok && b.token != ""
	p.mu.Unlock()
	if !known {
		if _, err := p.learn(ctx, st.ID); err != nil {
			return err
		}
	}
	p.mu.Lock()
	p.boxes[st.ID].traffic = st.Traffic
	p.mu.Unlock()
	return nil
}

// readBack recovers a running hub's state: a connect gives its tokens
// again, and the store's token is in the hub.
func (p *Pool) readBack(ctx context.Context, h listed) (hubState, error) {
	sb, err := p.c.connectSandbox(ctx, h.SandboxID, min(Lease, p.life("hub")))
	if err != nil {
		return hubState{}, err
	}
	p.mu.Lock()
	p.boxes[h.SandboxID] = &box{token: sb.EnvdAccessToken, domain: deref(sb.Domain), traffic: deref(sb.TrafficAccessToken), role: "hub", started: h.StartedAt, ends: h.EndAt}
	p.mu.Unlock()
	var out strings.Builder
	code, err := p.c.exec(ctx, envd{id: h.SandboxID, token: sb.EnvdAccessToken, domain: deref(sb.Domain)}, []string{"cat", hubTokenFile}, nil, execIO{stdout: &out})
	if err == nil && (code != 0 || strings.TrimSpace(out.String()) == "") {
		err = fmt.Errorf("hub %s keeps no store token", h.SandboxID)
	}
	if err != nil {
		return hubState{}, err
	}
	st := hubState{ID: h.SandboxID, Token: strings.TrimSpace(out.String()), Traffic: deref(sb.TrafficAccessToken), Domain: deref(sb.Domain)}
	return st, p.saveHub(st)
}

// startHub makes a hub: a small sandbox, the laptop's binary put in it
// (its store is not up to serve it), and `lattice pod store` started
// detached with a token the laptop made; it returns once the store
// answers. A hub that fails on the way is killed.
func (p *Pool) startHub(ctx context.Context) (hubState, error) {
	if p.bin == nil {
		return hubState{}, fmt.Errorf("pool %s: no lattice binary for the hub", p.Cfg.Name)
	}
	local, err := p.bin()
	if err != nil {
		return hubState{}, err
	}
	tok := make([]byte, 32)
	_, _ = rand.Read(tok) // crypto/rand.Read does not fail
	st := hubState{Token: hex.EncodeToString(tok)}
	_, err = p.createAnd(ctx, spec{name: pool.HubBox, role: "hub", cpu: hubCPU, mem: hubMemory}, func(id string) error {
		p.mu.Lock()
		b := p.boxes[id]
		p.mu.Unlock()
		st.ID, st.Traffic, st.Domain = id, b.traffic, b.domain
		if err := p.saveHub(st); err != nil {
			return err
		}
		return p.runStore(ctx, envd{id: id, token: b.token, domain: b.domain}, local, st.Token)
	})
	if err != nil {
		if rerr := os.Remove(p.hubPath()); rerr != nil && !errors.Is(rerr, os.ErrNotExist) {
			err = errors.Join(err, rerr)
		}
		return hubState{}, err
	}
	return st, nil
}

// hubBin is where the hub runs lattice from.
const hubBin = "/usr/local/bin/lattice"

// storeCommand starts the store, keeping its token in hubTokenFile first.
// The token comes in the environment, never on a command line.
const storeCommand = `umask 077 && mkdir -p /root/.lattice ` + pool.Root + ` && printf %s "$` + pool.StoreTokenEnv + `" > ` + hubTokenFile +
	` && exec ` + hubBin + ` pod store --listen :7070 >>/root/.lattice/store.log 2>&1`

// storeReady waits, in the hub, for the store to answer.
const storeReady = `i=0; until curl -fsS -o /dev/null -H "Authorization: Bearer $` + pool.StoreTokenEnv + `" http://127.0.0.1:7070/v1/id; do i=$((i+1)); [ "$i" -ge 150 ] && exit 1; sleep 0.2; done`

// runStore puts the binary at local in hub e and starts the store there.
func (p *Pool) runStore(ctx context.Context, e envd, local, tok string) error {
	f, err := os.Open(local)
	if err != nil {
		return fmt.Errorf("pool %s: the hub's binary: %w", p.Cfg.Name, err)
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return fmt.Errorf("pool %s: the hub's binary: %w", p.Cfg.Name, err)
	}
	if err := p.c.upload(ctx, e, hubBin, f, fi.Size()); err != nil {
		return fmt.Errorf("pool %s: put lattice in the hub: %w", p.Cfg.Name, err)
	}
	env := map[string]string{pool.StoreTokenEnv: tok}
	if err := p.run(ctx, e, []string{"chmod", "755", hubBin}, nil); err != nil {
		return fmt.Errorf("pool %s: chmod lattice in the hub: %w", p.Cfg.Name, err)
	}
	if _, err := p.c.startDetached(ctx, e, []string{"sh", "-c", storeCommand}, env); err != nil {
		return fmt.Errorf("pool %s: start the hub's store: %w", p.Cfg.Name, err)
	}
	if err := p.run(ctx, e, []string{"sh", "-c", storeReady}, env); err != nil {
		return fmt.Errorf("pool %s: the hub's store did not answer (its log is /root/.lattice/store.log in the hub): %w", p.Cfg.Name, err)
	}
	return nil
}
