package pod

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/actava-ai/lattice/internal/pool"
)

const testToken = "s3cret"

// testStore serves hub behind httptest.
func testStore(t *testing.T, hub string) (*Store, *httptest.Server) {
	t.Helper()
	s, err := NewStore(hub, testToken, nil)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(func() { srv.Close(); s.Close() })
	return s, srv
}

// storeRes is one reply of the store, read whole.
type storeRes struct {
	code   int
	header http.Header
	body   []byte
}

func storeReq(t *testing.T, srv *httptest.Server, method, path, token string, body io.Reader) storeRes {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), method, srv.URL+path, body)
	if err != nil {
		t.Fatal(err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return storeRes{resp.StatusCode, resp.Header, b}
}

// rawTar is a gzipped tar of hdrs, each with its body.
func rawTar(t *testing.T, hdrs ...tarItem) *bytes.Buffer {
	t.Helper()
	var b bytes.Buffer
	gz := gzip.NewWriter(&b)
	tw := tar.NewWriter(gz)
	for _, it := range hdrs {
		h := it.hdr
		h.Size = int64(len(it.body))
		if h.Typeflag == 0 {
			h.Typeflag = tar.TypeReg
		}
		h.Mode = 0o644
		if err := tw.WriteHeader(&h); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(it.body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return &b
}

type tarItem struct {
	hdr  tar.Header
	body string
}

func file(name, body string) tarItem { return tarItem{tar.Header{Name: name}, body} }
func del(name string) tarItem {
	return tarItem{hdr: tar.Header{Name: name, Format: tar.FormatPAX, PAXRecords: map[string]string{relayDelete: "1"}}}
}

func push(t *testing.T, srv *httptest.Server, items ...tarItem) StoreReply {
	t.Helper()
	resp := storeReq(t, srv, http.MethodPost, "/v1/push", testToken, rawTar(t, items...))
	if resp.code != http.StatusOK {
		t.Fatalf("push: %d: %s", resp.code, resp.body)
	}
	var r StoreReply
	if err := json.Unmarshal(resp.body, &r); err != nil {
		t.Fatal(err)
	}
	return r
}

// pulled is one pull's reply: its entries in order, as "path=body" or
// "-path" for a delete, and its sequence number.
func pulled(t *testing.T, srv *httptest.Server, since int64, prefixes ...string) ([]string, int64, string) {
	t.Helper()
	q := url.Values{"since": {strconv.FormatInt(since, 10)}, "prefix": prefixes}
	resp := storeReq(t, srv, http.MethodGet, "/v1/pull?"+q.Encode(), testToken, nil)
	if resp.code != http.StatusOK {
		t.Fatalf("pull: %d", resp.code)
	}
	var got []string
	err := readRelay(bytes.NewReader(resp.body), 0, func(e relayEntry) error {
		if e.Delete {
			got = append(got, "-"+e.Rel)
			return nil
		}
		b, err := io.ReadAll(e.Body)
		got = append(got, e.Rel+"="+string(b))
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	seq, _ := strconv.ParseInt(resp.header.Get(StoreSeqHeader), 10, 64)
	return got, seq, resp.header.Get(StoreIDHeader)
}

func TestStoreRefusesWithoutTheToken(t *testing.T) {
	_, srv := testStore(t, t.TempDir())
	for _, tc := range []struct {
		name, token string
		want        int
	}{{"none", "", http.StatusUnauthorized}, {"wrong", "nope", http.StatusUnauthorized}, {"right", testToken, http.StatusOK}} {
		t.Run(tc.name, func(t *testing.T) {
			for _, path := range []string{"/v1/id", "/v1/pull", "/v1/file?path=x"} {
				if got := storeReq(t, srv, http.MethodGet, path, tc.token, nil).code; (got == http.StatusUnauthorized) != (tc.want == http.StatusUnauthorized) {
					t.Errorf("%s with token %q: %d, want %d", path, tc.token, got, tc.want)
				}
			}
		})
	}
	if _, err := NewStore(t.TempDir(), "", nil); err == nil {
		t.Error("a store without a token started")
	}
}

// Nothing outside the root is written or read, and a push with one bad
// entry changes nothing.
func TestStoreRefusesPathEscapes(t *testing.T) {
	parent := t.TempDir()
	hub := filepath.Join(parent, "hub")
	if err := os.Mkdir(hub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(parent, "secret"), []byte("no"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(parent, filepath.Join(hub, "out")); err != nil {
		t.Fatal(err)
	}
	_, srv := testStore(t, hub)
	for _, tc := range []struct {
		name string
		item tarItem
	}{
		{"dotdot", file("../escaped", "x")},
		{"inner dotdot", file("a/../../escaped", "x")},
		{"absolute", file("/tmp/escaped", "x")},
		{"through a symlink", file("out/escaped", "x")},
		{"symlink entry", tarItem{tar.Header{Name: "link", Typeflag: tar.TypeSymlink, Linkname: "/etc/passwd"}, ""}},
		{"temporary name", file("a/"+relayTemp+"x", "x")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resp := storeReq(t, srv, http.MethodPost, "/v1/push", testToken, rawTar(t, file("ok.txt", "fine"), tc.item))
			if resp.code == http.StatusOK {
				t.Fatalf("push accepted")
			}
			if _, err := os.Stat(filepath.Join(parent, "escaped")); err == nil {
				t.Fatal("a file was written outside the root")
			}
			if _, err := os.Stat(filepath.Join(hub, "ok.txt")); err == nil {
				t.Error("the good entry of a refused push was applied")
			}
		})
	}
	for _, path := range []string{"/v1/file?path=../secret", "/v1/file?path=out/secret", "/v1/pull?prefix=../"} {
		if resp := storeReq(t, srv, http.MethodGet, path, testToken, nil); resp.code == http.StatusOK {
			t.Errorf("%s: %d, read %q", path, resp.code, resp.body)
		}
	}
}

func TestReadRelayCapsAFile(t *testing.T) {
	err := readRelay(rawTar(t, file("big", "12345")), 4, func(relayEntry) error { return nil })
	if err == nil || !strings.Contains(err.Error(), "over") {
		t.Errorf("a file over the cap: %v", err)
	}
}

// A push lands on the hub's disk and comes back in a pull; a pull since S
// has only what changed after S, deletes included, oldest first, each path
// once at its latest.
func TestStorePushThenPull(t *testing.T) {
	hub := t.TempDir()
	_, srv := testStore(t, hub)
	r1 := push(t, srv, file("runs/c/units/a/summary.md", "one"), file("feed/c/1-a.json", "{}"), file("mail/b/m1.json", "hi"))
	if r1.From != 0 || r1.Seq != 3 {
		t.Errorf("first push: %+v", r1)
	}
	if b, _ := os.ReadFile(filepath.Join(hub, "runs/c/units/a/summary.md")); string(b) != "one" {
		t.Errorf("hub holds %q", b)
	}
	got, seq, _ := pulled(t, srv, 0, "runs", "mail")
	if want := []string{"runs/c/units/a/summary.md=one", "mail/b/m1.json=hi"}; !slices.Equal(got, want) || seq != 3 {
		t.Errorf("pull since 0 = %q at %d, want %q", got, seq, want)
	}
	r2 := push(t, srv, file("runs/c/units/a/summary.md", "two"), del("mail/b/m1.json"), file("runs/c/units/a/summary.md", "three"))
	if r2.From != 3 || r2.Seq != 6 {
		t.Errorf("second push: %+v", r2)
	}
	got, seq, _ = pulled(t, srv, 3)
	if want := []string{"-mail/b/m1.json", "runs/c/units/a/summary.md=three"}; !slices.Equal(got, want) || seq != 6 {
		t.Errorf("pull since 3 = %q at %d, want %q", got, seq, want)
	}
	if got, _, _ := pulled(t, srv, 6); len(got) != 0 {
		t.Errorf("pull since the latest = %q", got)
	}
	if b := storeReq(t, srv, http.MethodGet, "/v1/file?path=runs/c/units/a/summary.md", testToken, nil).body; string(b) != "three" {
		t.Errorf("file = %q", b)
	}
}

// The laptop writes on the hub without the API: the next pull numbers what
// it wrote and what it deleted.
func TestStoreSeesTheLaptopsWrites(t *testing.T) {
	hub := t.TempDir()
	_, srv := testStore(t, hub)
	push(t, srv, file("pods/old.0.json", "{}"))
	_, seq, _ := pulled(t, srv, 0)
	put(t, hub, "runs/c/units.json", []byte(`{"u":1}`), 1)
	if err := os.Remove(filepath.Join(hub, "pods/old.0.json")); err != nil {
		t.Fatal(err)
	}
	got, _, _ := pulled(t, srv, seq)
	slices.Sort(got)
	if want := []string{"-pods/old.0.json", `runs/c/units.json={"u":1}`}; !slices.Equal(got, want) {
		t.Errorf("pull after the laptop's writes = %q, want %q", got, want)
	}
	put(t, hub, "runs/c/units.json", []byte(`{"u":2}`), 2)
	if got, _, _ := pulled(t, srv, 0, "runs"); !slices.Equal(got, []string{`runs/c/units.json={"u":2}`}) {
		t.Errorf("pull after a rewrite = %q", got)
	}
}

// A store started again over the same disk is a new store: a new id, its
// numbers from the start.
func TestStoreRestartIsANewID(t *testing.T) {
	hub := t.TempDir()
	s1, srv1 := testStore(t, hub)
	push(t, srv1, file("a", "1"), file("b", "2"))
	s2, srv2 := testStore(t, hub)
	if s1.ID() == s2.ID() {
		t.Fatal("the same id after a restart")
	}
	var r StoreReply
	if err := json.Unmarshal(storeReq(t, srv2, http.MethodGet, "/v1/id", testToken, nil).body, &r); err != nil {
		t.Fatal(err)
	}
	if r.ID != s2.ID() || r.Seq != 0 {
		t.Errorf("new store: %+v", r)
	}
	got, seq, id := pulled(t, srv2, 0)
	if len(got) != 2 || seq != 2 || id != s2.ID() {
		t.Errorf("new store's first pull: %q at %d from %s", got, seq, id)
	}
}

// storeRef points a relay at srv.
func storeRef(srv *httptest.Server) pool.StoreRef {
	return pool.StoreRef{URL: srv.URL, Token: testToken}
}
