package poolctl

// Writing the shared volume.
// What the laptop writes on the volume it writes as shell lines run in the
// hub; each line here is chosen from what the volume allows. A Modal
// Volume allows everything; a Daytona bucket volume refuses rename, append
// and mode changes, and needs no commit or reload.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/actava-ai/lattice/internal/pool"
)

// hubExec runs argv in the hub, returning its stdout; a non-zero exit is
// an error carrying stderr.
func (c *Ctl) hubExec(ctx context.Context, argv ...string) ([]byte, error) {
	return c.hubExecIn(ctx, nil, argv...)
}

func (c *Ctl) hubExecIn(ctx context.Context, stdin io.Reader, argv ...string) ([]byte, error) {
	if c.hubIn != nil {
		return c.hubIn(ctx, stdin, argv...)
	}
	var out, errb bytes.Buffer
	code, err := c.B.Exec(ctx, c.hub, argv, pool.ExecOpts{Stdin: stdin, Stdout: &out, Stderr: &errb})
	if err != nil {
		return nil, err
	}
	if code != 0 {
		return nil, &hubExit{argv0: argv[0], code: code, stderr: errb.String()}
	}
	return out.Bytes(), nil
}

// hubExit is a command in the hub that ran and exited non-zero: as against
// one that could not be run or heard from.
type hubExit struct {
	argv0  string
	code   int
	stderr string
}

func (e *hubExit) Error() string {
	return fmt.Sprintf("hub: %s exited %d: %s", e.argv0, e.code, e.stderr)
}

// exitedWith says whether err is a hub command that exited code.
func exitedWith(err error, code int) bool {
	e, ok := errors.AsType[*hubExit](err)
	return ok && e.code == code
}

// commit is what ends a write on the volume: sync on a volume whose
// writes others see only after a commit (Modal), nothing on one that
// publishes a file when it is closed.
func commit(v pool.VolumeTraits) string {
	if v.NeedsRefresh {
		return " && sync /lattice"
	}
	return ""
}

// binNotWhole is binCheckScript's exit when a copy is there but is not
// the binary whole: another size or hash, a write that died partway.
const binNotWhole = 3

// binCheckScript passes when the lattice binary on the volume ($0) can be
// used. Where the volume renames, `test -x` as ever: the binary is
// installed under a temporary name and moved, so a copy there is whole.
// Where it cannot, a copy is written in place, so it must also be $1
// bytes long and its sha256 start with $2 (by size alone where the image
// has no sha256sum); one that is not exits binNotWhole, and none exits 1.
func binCheckScript(v pool.VolumeTraits) string {
	if v.Rename {
		return `test -x "$0"`
	}
	nw := strconv.Itoa(binNotWhole)
	return `test -f "$0" || exit 1; [ $(wc -c <"$0") -eq "$1" ] || exit ` + nw + `; command -v sha256sum >/dev/null || exit 0; case $(sha256sum <"$0") in "$2"*) exit 0;; esac; exit ` + nw
}

// hubCopyScript copies the binary on the volume ($0) to the hub's local
// disk ($1); a volume without modes gives a file that needs one there.
func hubCopyScript(v pool.VolumeTraits) string {
	if v.Chmod {
		return `test -x "$1" || cp "$0" "$1"`
	}
	return `test -x "$1" || { cp "$0" "$1" && chmod 755 "$1"; }`
}

// putAtomicScript writes stdin to $0: under a temporary name, then
// renamed, so a reader never sees half a file; written whole in place
// where the volume cannot rename (readers retry a torn read, pool.ReadRetry).
func putAtomicScript(v pool.VolumeTraits) string {
	if v.Rename {
		return `mkdir -p "$(dirname "$0")" && t="$0.tmp.$$" && trap 'rm -f "$t"' EXIT && cat >"$t" && mv "$t" "$0"` + commit(v)
	}
	return `mkdir -p "$(dirname "$0")" && cat >"$0"` + commit(v)
}

// putTreeScript unpacks a gzipped tar on stdin into $0, with tar's extra
// option $1. Owners, modes and times are not restored on any volume: a
// bucket volume refuses them, and the files need none of them.
func putTreeScript(v pool.VolumeTraits) string {
	return `mkdir -p "$0" && tar --no-same-owner --no-same-permissions -m $1 -xzf - -C "$0"` + commit(v)
}

// appendScript adds stdin to the end of file $1 (after a guard, which
// exits the script when the file's folder is not there). Where the volume
// cannot append, the file is rewritten whole with the text at its end;
// where it cannot change modes, its mode is left alone.
func appendScript(v pool.VolumeTraits, guard string) string {
	var b strings.Builder
	b.WriteString(guard)
	if v.Append {
		b.WriteString(`cat >> "$1"`)
	} else {
		b.WriteString(`t=$(mktemp) && trap 'rm -f "$t"' EXIT && { cat "$1" 2>/dev/null; cat; } >"$t" && cat "$t" >"$1"`)
	}
	if v.Chmod {
		b.WriteString(` && chmod 644 "$1"`)
	}
	return b.String()
}

// tarBase64 is list's paths (one a line on its stdout) as a gzipped tar
// in base64 on stdout. A pipeline's status is its last command's, and sh
// has no pipefail everywhere, so tar's own status is kept in a file and
// its messages in another. tar failing to read a file (2, as ESTALE on a
// bucket volume) fails the script instead of passing on a tar without it.
// The races a running unit makes are not failures, as before: a file
// removed between find and tar ("Cannot stat: No such file or directory",
// "file removed before we read it", 2 in GNU tar) or changed as it was
// read (1).
func tarBase64(list string) string {
	return `s=$(mktemp) && e=$(mktemp) || exit 1; trap 'rm -f "$s" "$e"' EXIT; ` +
		`{ ` + list + ` | tar -czf - -T - 2>"$e"; echo $? >"$s"; } | base64 || exit 1; ` +
		`[ "$(cat "$s")" -lt 2 ] && exit 0; ` +
		`grep -iv -e 'Cannot stat: No such file or directory' -e 'file removed before we read it' -e 'file changed as we read it' -e 'Exiting with failure status due to previous errors' "$e" >&2 && exit 1; exit 0`
}

// collectScript is Collect's: every file under $1 in folder $0, which
// missing exits 3.
var collectScript = `cd "$0" 2>/dev/null || exit 3; ` + tarBase64(`find . -type f -size -"$1"`)

// pullScript is PullTree's: the files under pullMaxFile in folders $0 and
// $1 under the volume's root, those newer only (find's test) when it is
// set; nothing when none.
func pullScript(newer string) string {
	return `cd /lattice || exit 1; f=$(find "$0" "$1" -type f -size -` + pullMaxFile + ` ` + newer + ` 2>/dev/null); [ -z "$f" ] && exit 0; ` + tarBase64(`printf '%s\n' "$f"`)
}

// packBin is the hub's lattice when results come home through `lattice
// pod pack` (a volume that cannot rename: a bucket, where tar's reads one
// by one took 85 s for 1,001 small files); "" for the shell lines (Modal,
// unchanged, or before Up).
func (c *Ctl) packBin() string {
	if c.B.Volume().Rename {
		return ""
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.hubBin
}

// collectPackScript is collectScript through `lattice pod pack` ($2, the
// hub's lattice): every file under $1 bytes in folder $0, which missing
// exits 3.
const collectPackScript = `cd "$0" 2>/dev/null || exit 3; exec "$2" pod pack --max-file "$1" .`

// pullPackScript is pullScript through `lattice pod pack` ($2): the files
// under pullMaxBytes in folders $0 and $1 under the volume's root, those
// changed after since only when it is set.
func pullPackScript(since time.Time) string {
	newer := ""
	if !since.IsZero() {
		newer = " --newer " + strconv.FormatInt(since.Unix(), 10)
	}
	return `cd /lattice || exit 1; exec "$2" pod pack --max-file ` + strconv.Itoa(pullMaxBytes) + newer + ` "$0" "$1"`
}

// podEnv is argv run with the volume's traits in the environment, for a
// `lattice pod` command run as root, which gets no agent's variables.
func podEnv(v pool.VolumeTraits, argv []string) []string {
	if e := v.Env(); e != "" {
		return append([]string{"env", pool.VolumeEnv + "=" + e}, argv...)
	}
	return argv
}
