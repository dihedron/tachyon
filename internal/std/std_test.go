package std_test

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dihedron/quarterback/internal/event"
	"github.com/dihedron/quarterback/internal/inventory"
	"github.com/dihedron/quarterback/internal/lang"
	"github.com/dihedron/quarterback/internal/plugin"
	"github.com/dihedron/quarterback/internal/secret"
	"github.com/dihedron/quarterback/internal/std"
	pluginv1 "github.com/dihedron/quarterback/pkg/plugin/v1"
	"github.com/dihedron/quarterback/pkg/sdk/sdktest"
)

// bench runs plays against this machine.
type bench struct {
	t    *testing.T
	env  std.Env
	work string // what the plays call W
	bus  *event.Bus
}

func newBench(t *testing.T) *bench {
	t.Helper()
	if _, err := exec.LookPath("sh"); err != nil || os.Getuid() < 0 {
		t.Skip("no POSIX sh here")
	}
	return &bench{t: t, bus: event.NewBus("", nil, nil), env: std.Env{Version: "1.0.0", Root: t.TempDir(), RunDir: t.TempDir()}, work: t.TempDir()}
}

// prelude is ahead of every body: h is the host and W the work directory.
const prelude = `
load("@op//cmd", "cmd")
load("@op//conn", "conn")
load("@op//facts", "facts")
load("@op//file", "file")
load("@op//http", "http")
load("@op//pkg", "pkg")
load("@op//service", "service")
load("@op//system", "system")
load("@op//user", "user")
W = %q
def kind(f, *args, **kw):
    return attempt(f, *args, **kw).error.kind
def main(ctx):
    h = host("a")
    return [%s]
`

// eval gives the values of the expressions, as Starlark prints them.
func (b *bench) eval(exprs ...string) string {
	b.t.Helper()
	v, err := b.play(sdktest.Shell{}, exprs...)
	if err != nil {
		b.t.Fatal(err)
	}
	return v
}

func (b *bench) play(target sdktest.Target, exprs ...string) (string, error) {
	b.t.Helper()
	set, err := plugin.Embed(b.t.Context(), std.Plugin(b.env), plugin.Options{Transport: target, Events: b.bus})
	if err != nil {
		return "", err
	}
	defer set.Close()
	file := filepath.Join(b.env.Root, "site.star")
	if err := os.WriteFile(file, fmt.Appendf(nil, prelude, b.work, strings.Join(exprs, ",\n        ")), 0o600); err != nil {
		return "", err
	}
	l, err := lang.NewLoader(lang.LoaderOptions{Root: b.env.Root, Ops: set.Ops})
	if err != nil {
		return "", err
	}
	defer func() { _ = l.Close() }()
	p, err := lang.Load(l, file, "")
	if err != nil {
		return "", err
	}
	inv, err := inventory.NewBuilder().Build()
	if err != nil {
		return "", err
	}
	v, err := p.Run(b.t.Context(), lang.RunOptions{Inventory: inv, Now: time.Now(), Resolve: secret.Resolver{Root: b.env.Root}.Resolve})
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(v.String()), nil
}

func (b *bench) want(want string, exprs ...string) {
	b.t.Helper()
	if got := b.eval(exprs...); got != want {
		b.t.Errorf("%s\ngot  %s\nwant %s", strings.Join(exprs, "\n"), got, want)
	}
}

func (b *bench) write(name, data string) {
	b.t.Helper()
	if err := os.WriteFile(filepath.Join(b.work, name), []byte(data), 0o600); err != nil {
		b.t.Fatal(err)
	}
}

func (b *bench) has(name, data string) {
	b.t.Helper()
	got, err := os.ReadFile(filepath.Join(b.work, name))
	if err != nil || string(got) != data {
		b.t.Errorf("%s: %q, %v; want %q", name, got, err, data)
	}
}

// twice checks that the first run changes something and the second nothing.
func (b *bench) twice(call string) {
	b.t.Helper()
	sdktest.Idempotent(b.t, std.Plugin(b.env), sdktest.Shell{}, strings.ReplaceAll(call, "W/", b.work+"/"))
}

func TestCmd(t *testing.T) {
	b := newBench(t)
	if err := os.WriteFile(filepath.Join(b.env.Root, "job.sh"), []byte("echo \"$1 $X\"\nqb_have sh\nexit 3\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out := func(call string) string {
		return `(lambda r: (r.exit_code, r.stdout, r.stderr))(` + call + `.out)`
	}
	failed := func(call string) string {
		return `(lambda e: (e.kind, e.message))(attempt(` + call + `).error)`
	}
	b.want(`[True, (0, "a  b $HOME -n\n", ""), (0, "in", ""), (0, "/\n", ""), (1, "", ""), (0, "1 2\n", "")]`,
		`cmd.run(h, argv = ["true"]).changed`,
		out(`cmd.run(h, argv = ["echo", "a  b", "$HOME", "-n"])`),
		out(`cmd.run(h, argv = ["cat"], stdin = b"in")`),
		out(`cmd.run(h, argv = ["pwd"], dir = "/")`),
		out(`cmd.run(h, argv = ["false"], ok_codes = [0, 1])`),
		out(`cmd.run(h, argv = ["sh", "-c", "echo $A $B"], env = {"A": "1", "B": "2"})`))
	b.want(`[("exit_code", "sh: exit code 9: oops"), ("exit_code", "false: exit code 1"), ("exit_code", "true: exit code 0"), ("invalid_argument", "argv: no command"), "exit_code"]`,
		failed(`cmd.run, h, argv = ["sh", "-c", "echo oops >&2; exit 9"]`),
		failed(`cmd.run, h, argv = ["false"], ok_codes = [2]`),
		failed(`cmd.run, h, argv = ["true"], ok_codes = [2]`),
		failed(`cmd.run, h, argv = []`),
		`kind(cmd.run, h, argv = ["true"], dir = "/no/such/dir")`)
	b.want(`[(0, "x y\n/\n", "e\n"), (0, "in", ""), ("exit_code", "script: exit code 1"), (3, "a v\n", ""), "local_file", (0, "hi\n", ""), ("exit_code", "raw: exit code 2")]`,
		out(`cmd.sh(h, script = "echo $1\npwd\necho e >&2", args = ["x y"], dir = "/")`),
		out(`cmd.sh(h, script = "cat", stdin = b"in")`),
		failed(`cmd.sh, h, script = "false\necho not reached"`),
		out(`cmd.script(h, src = "job.sh", args = ["a"], env = {"X": "v"}, ok_codes = [3])`),
		`kind(cmd.script, h, src = "none.sh")`,
		out(`cmd.raw(h, line = "echo hi")`),
		failed(`cmd.raw, h, line = "exit 2"`))
}

func TestCmdEnsure(t *testing.T) {
	b := newBench(t)
	b.twice(`cmd.ensure(h, check = "test -e $1", script = "touch $1", args = ["W/made"])`)
	b.want(`[(False, "x\n"), "exit_code", ("exit_code", "check, after the script: exit code 1"), "exit_code"]`,
		`(lambda r: (r.changed, r.out.stdout))(cmd.query(h, script = "echo $1", args = ["x"]))`,
		`kind(cmd.query, h, script = "false")`,
		`(lambda e: (e.kind, e.message))(attempt(cmd.ensure, h, check = "false", script = "true").error)`,
		`kind(cmd.ensure, h, check = "false", script = "false")`)
}

func TestFileContent(t *testing.T) {
	b := newBench(t)
	b.twice(`file.content(h, path = "W/a", data = "one\ntwo\n")`)
	b.has("a", "one\ntwo\n")
	b.want(fmt.Sprintf(`["--- %[1]s\n+++ %[1]s\n@@ -1,2 +1,2 @@\n one\n-two\n+2\n", "%[1]s: mode 0644 -> 0600\n", "0600"]`, b.work+"/a"),
		`file.content(h, path = W + "/a", data = "one\n2\n").diff`,
		`file.content(h, path = W + "/a", data = "one\n2\n", mode = "0600").diff`,
		`file.stat(h, path = W + "/a").out.mode`)
	// a new content keeps the mode
	b.want(`["0600", True, False]`,
		`[file.content(h, path = W + "/a", data = "3"), file.stat(h, path = W + "/a").out.mode][1]`,
		`file.content(h, path = W + "/a", data = "", if_sha256 = "4e07408562bedb8b60ce05c1decfe3ad16b72230967de01f640b7e4729b49fce").changed`,
		`file.content(h, path = W + "/a", data = "").changed`)
	if err := os.Symlink("a", filepath.Join(b.work, "l")); err != nil {
		t.Fatal(err)
	}
	b.want(`["precondition", "precondition", "concurrent_modification", "invalid_argument", "invalid_argument", "invalid_argument", "invalid_argument", "precondition"]`,
		`kind(file.content, h, path = W + "/l", data = "x")`,
		`kind(file.content, h, path = W, data = "x")`,
		`kind(file.content, h, path = W + "/a", data = "x", if_sha256 = "00")`,
		`kind(file.content, h, path = W + "/a")`,
		`kind(file.content, h, path = "a", data = "x")`,
		`kind(file.content, h, path = W + "/a", data = "x", mode = "rw")`,
		`kind(file.content, h, path = W + "/a", data = "x", owner = "-x")`,
		`kind(file.content, h, path = W + "/no/a", data = "x")`)
	b.has("a", "")
	b.write("big", strings.Repeat("x\n", 200<<10))
	b.want(fmt.Sprintf(`["%[1]s: 409600 bytes -> 2 bytes\n", "%[1]s: 2 bytes -> 1 bytes\n"]`, b.work+"/big"),
		`file.content(h, path = W + "/big", data = "y\n").diff`, `file.content(h, path = W + "/big", data = "\x00").diff`)
	if left, _ := filepath.Glob(b.work + "/.qb*"); len(left) > 0 {
		t.Errorf("left behind: %v", left)
	}
}

func TestSecretContent(t *testing.T) {
	b := newBench(t)
	if err := os.WriteFile(filepath.Join(b.env.Root, "s"), []byte("hush"), 0o600); err != nil {
		t.Fatal(err)
	}
	b.twice(`file.content(h, path = "W/s", secret_data = secret("file:` + b.env.Root + `/s"), mode = "0600")`)
	b.has("s", "hush")
}

func TestFileCopyAndFetch(t *testing.T) {
	b := newBench(t)
	big := strings.Repeat("0123456789abcdef", 100<<10)
	if err := os.WriteFile(filepath.Join(b.env.Root, "src"), []byte(big), 0o600); err != nil {
		t.Fatal(err)
	}
	b.twice(`file.copy(h, src = "src", dest = "W/d", mode = "0640")`)
	b.has("d", big)
	b.twice(`file.copy(h, src = "src", dest = "W/d", mode = "0600")`)
	b.twice(`file.fetch(h, path = "W/d", dest = "got/d")`)
	b.twice(`file.fetch(h, path = "W/d")`)
	for _, f := range []string{b.env.Root + "/got/d", b.env.RunDir + "/fetch/target" + b.work + "/d"} {
		if got, err := os.ReadFile(f); err != nil || string(got) != big {
			t.Errorf("%s: %d bytes, %v", f, len(got), err)
		}
	}
	b.want(`["local_file", "precondition", "error", "invalid_argument", "héé", b"héé", 5]`,
		`kind(file.copy, h, src = "none", dest = W + "/d")`,
		`kind(file.copy, h, src = "src", dest = W)`,
		`kind(file.read, h, path = W + "/d")`,
		`kind(file.read, h, path = "d")`,
		`[file.content(h, path = W + "/r", data = "héé"), file.read(h, path = W + "/r").out.text][1]`,
		`file.read(h, path = W + "/r").out.data`, `file.read(h, path = W + "/r").out.size`)
	b.env.RunDir = ""
	b.want(`["invalid_argument"]`, `kind(file.fetch, h, path = W + "/d")`)
}

func TestFilePaths(t *testing.T) {
	b := newBench(t)
	b.twice(`file.directory(h, path = "W/d/e/f", parents = True, mode = "0700")`)
	b.twice(`file.directory(h, path = "W/d", mode = "0750")`)
	b.twice(`file.attrs(h, path = "W/d", mode = "0700")`)
	b.twice(`file.link(h, path = "W/l", target = "d")`)
	b.twice(`file.link(h, path = "W/l", target = "d/e")`)
	b.write("f", "x")
	b.twice(`file.link(h, path = "W/f", target = "d", force = True)`)
	b.write("f2", "x")
	b.want(`["precondition", "precondition", "precondition", "precondition", "precondition", "invalid_argument", "error", "invalid_argument"]`,
		`kind(file.directory, h, path = W + "/x/y")`,
		`kind(file.directory, h, path = W + "/f2")`,
		`kind(file.attrs, h, path = W + "/l", mode = "0600")`,
		`kind(file.link, h, path = W + "/f2", target = "d")`,
		`kind(file.link, h, path = W + "/d", target = "d", force = True)`,
		`kind(file.link, h, path = W + "/l", target = "")`,
		`kind(file.absent, h, path = W + "/d")`,
		`kind(file.absent, h, path = "/", recurse = True)`)
	b.want(`[("link", "d/e"), (True, "file", 1, "2d711642b726b04401627ca9fbac32f5c8530fb1903cc4db02258717921a4881"), (False, "absent"), True]`,
		`(lambda s: (s.type, s.target))(file.stat(h, path = W + "/l").out)`,
		`(lambda s: (s.exists, s.type, s.size, s.sha256))(file.stat(h, path = W + "/f2", checksum = True).out)`,
		`(lambda s: (s.exists, s.type))(file.stat(h, path = W + "/none").out)`,
		`file.stat(h, path = W + "/f2").out.mtime.startswith("20")`)
	b.twice(`file.absent(h, path = "W/l")`)
	b.twice(`file.absent(h, path = "W/f2")`)
	b.twice(`file.absent(h, path = "W/d", recurse = True)`)
}

func TestFind(t *testing.T) {
	b := newBench(t)
	b.write("b.log", "12345")
	b.write("a b.log", "1")
	b.write("c.txt", "")
	if err := os.Mkdir(b.work+"/d", 0o700); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-73 * time.Hour)
	if err := os.Chtimes(b.work+"/b.log", old, old); err != nil {
		t.Fatal(err)
	}
	names := func(args string) string {
		return `[p[len(W) + 1:] for p in file.find(h, root = W` + args + `).out.paths]`
	}
	b.want(`[["a b.log", "b.log", "c.txt"], ["a b.log", "b.log"], ["", "d"], ["b.log"], ["b.log"], [], ["b.log"], []]`,
		names(""), names(`, glob = "*.log"`), names(`, type = "directory"`), names(`, older_than_days = 2`), names(`, older_than_days = 3`),
		names(`, older_than_days = 4`), names(`, min_size = 5`), names(`, min_size = 6`))
	b.want(`["precondition", "invalid_argument", "invalid_argument"]`, `kind(file.find, h, root = W + "/c.txt")`, `kind(file.find, h, root = "x")`, `kind(file.find, h, root = W, min_size = -1)`)
}

func TestTempdir(t *testing.T) {
	b := newBench(t)
	dirs := strings.Split(b.eval(`file.tempdir(h).out.path`, `file.tempdir(h, keep = True).out.path`), `"`)
	if _, err := os.Stat(dirs[1]); !strings.HasPrefix(dirs[1], "/tmp/") || !os.IsNotExist(err) {
		t.Errorf("%s: %v", dirs[1], err)
	}
	if fi, err := os.Stat(dirs[3]); err != nil || fi.Mode().Perm() != 0o700 {
		t.Errorf("%s: %v", dirs[3], err)
	}
	_ = os.Remove(dirs[3])
}

func TestUnpack(t *testing.T) {
	b := newBench(t)
	var tarball bytes.Buffer
	gz := gzip.NewWriter(&tarball)
	w := tar.NewWriter(gz)
	_ = w.WriteHeader(&tar.Header{Name: "app-1.0/bin/app", Mode: 0o755, Size: 2})
	_, _ = io.WriteString(w, "hi")
	_, _ = w.Close(), gz.Close()
	var zipped bytes.Buffer
	z := zip.NewWriter(&zipped)
	f, _ := z.Create("z/app")
	_, _ = io.WriteString(f, "zip")
	_ = z.Close()
	for name, data := range map[string][]byte{"a.tar.gz": tarball.Bytes(), "a.zip": zipped.Bytes(), "bad.tgz": []byte("no"), "a.rar": nil} {
		if err := os.WriteFile(filepath.Join(b.env.Root, name), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	b.twice(`file.unpack(h, src = "a.tar.gz", dest = "W/opt", creates = "W/opt/bin/app", strip = 1)`)
	b.has("opt/bin/app", "hi")
	if _, err := exec.LookPath("unzip"); err == nil {
		b.twice(`file.unpack(h, src = "a.zip", dest = "W/z", creates = "W/z/z/app")`)
		b.has("z/z/app", "zip")
	}
	b.want(`["error", "precondition", "invalid_argument", "invalid_argument", "local_file"]`,
		`kind(file.unpack, h, src = "bad.tgz", dest = W + "/opt", creates = W + "/opt/x")`,
		`kind(file.unpack, h, src = "a.tar.gz", dest = W + "/opt", creates = W + "/opt/x")`,
		`kind(file.unpack, h, src = "a.rar", dest = W + "/opt", creates = W + "/opt/x")`,
		`kind(file.unpack, h, src = "a.zip", dest = W + "/opt", creates = W + "/opt/x", strip = 1)`,
		`kind(file.unpack, h, src = "none.tar", dest = W + "/opt", creates = W + "/opt/x")`)
	if left, _ := filepath.Glob(b.work + "/opt/.qb*"); len(left) > 0 {
		t.Errorf("left behind: %v", left)
	}
}

func TestEdit(t *testing.T) {
	b := newBench(t)
	b.write("c", "Port 22\n#PermitRootLogin yes\nEnd")
	b.twice(`file.line(h, path = "W/c", line = "PermitRootLogin no", match = "^#?PermitRootLogin ")`)
	b.twice(`file.block(h, path = "W/c", block = "Match all\n  X yes", after = "^Port")`)
	b.twice(`file.replace(h, path = "W/c", regex = "^Port (\\d\\d)$", repl = "Port 2$1")`)
	b.has("c", "Port 222\n# BEGIN managed by quarterback\nMatch all\n  X yes\n# END managed by quarterback\nPermitRootLogin no\nEnd\n")
	b.twice(`file.line(h, path = "W/new", line = "x", create = True, mode = "0600")`)
	b.has("new", "x\n")
	b.want(`["precondition", False, "invalid_argument", False]`,
		`kind(file.line, h, path = W + "/none", line = "x")`,
		`file.line(h, path = W + "/none", line = "x", state = "absent", create = True).changed`,
		`kind(file.replace, h, path = W + "/c", regex = "End", repl = "End End")`,
		`file.stat(h, path = W + "/none").out.exists`)
}

// racing changes a file after the operation has read it.
type racing struct {
	sdktest.Shell
	file string
}

func (r racing) Exec(ctx context.Context, h *inventory.Host, user string, q *pluginv1.ExecRequest) (*pluginv1.ExecResponse, error) {
	if q.GetName() == "file_write" {
		if err := os.WriteFile(r.file, []byte("theirs"), 0o600); err != nil {
			return nil, err
		}
	}
	return r.Shell.Exec(ctx, h, user, q)
}

func TestConcurrentModification(t *testing.T) {
	b := newBench(t)
	for _, call := range []string{
		`file.line(h, path = %q, line = "x")`, `file.block(h, path = %q, block = "x")`,
		`file.replace(h, path = %q, regex = "ours", repl = "x")`, `file.content(h, path = %q, data = "x")`,
	} {
		b.write("f", "ours")
		v, err := b.play(racing{file: b.work + "/f"}, fmt.Sprintf(call, b.work+"/f"))
		if err == nil || !strings.Contains(err.Error(), "changed by someone else") {
			t.Errorf("%s: %v, %v", call, v, err)
		}
		b.has("f", "theirs")
	}
}

func TestDownloadAndHTTP(t *testing.T) {
	b := newBench(t)
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprintf(w, "leaked:%s", r.Header.Get("X-Token"))
	}))
	defer other.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/file":
			_, _ = io.WriteString(w, "data")
		case "/echo":
			body, _ := io.ReadAll(r.Body)
			w.Header().Set("X-Seen", r.Header.Get("X-A")+r.Header.Get("X-Token"))
			w.WriteHeader(http.StatusCreated)
			_, _ = fmt.Fprintf(w, "%s %s", r.Method, body)
		case "/away":
			http.Redirect(w, r, other.URL, http.StatusFound)
		case "/big":
			_, _ = w.Write(make([]byte, 5<<20))
		default:
			http.Error(w, "gone away", http.StatusGone)
		}
	}))
	defer srv.Close()
	if err := os.WriteFile(filepath.Join(b.env.Root, "tok"), []byte("T"), 0o600); err != nil {
		t.Fatal(err)
	}
	token := `{"X-Token": secret("file:` + b.env.Root + `/tok")}`
	sum := sha256.Sum256([]byte("data"))
	hexsum := hex.EncodeToString(sum[:])
	b.twice(`file.download(h, url = "` + srv.URL + `/file", dest = "W/f", sha256 = "` + hexsum + `")`)
	b.has("f", "data")
	b.twice(`file.download(h, url = "` + srv.URL + `/file", dest = "W/f", sha256 = "` + hexsum + `", mode = "0600")`)
	b.twice(`file.download(h, url = "` + srv.URL + `/file", dest = "W/any", insecure = True)`)
	if _, err := exec.LookPath("curl"); err == nil {
		b.twice(`file.download(h, url = "` + srv.URL + `/file", dest = "W/t", sha256 = "` + hexsum + `", via = "target")`)
		b.has("t", "data")
		b.want(`["checksum", "download"]`,
			`kind(file.download, h, url = "`+srv.URL+`/file", dest = W + "/x", sha256 = "`+strings.Repeat("0", 64)+`", via = "target")`,
			`kind(file.download, h, url = "`+srv.URL+`/gone", dest = W + "/x", insecure = True, via = "target")`)
	}
	b.want(`["checksum", "http_status", "invalid_argument", "invalid_argument", "invalid_argument", "invalid_argument", False]`,
		`kind(file.download, h, url = "`+srv.URL+`/file", dest = W + "/x", sha256 = "`+strings.Repeat("0", 64)+`")`,
		`kind(file.download, h, url = "`+srv.URL+`/gone", dest = W + "/x", insecure = True)`,
		`kind(file.download, h, url = "`+srv.URL+`/file", dest = W + "/x")`,
		`kind(file.download, h, url = "`+srv.URL+`/file", dest = W + "/x", sha256 = "abc")`,
		`kind(file.download, h, url = "file:///etc/passwd", dest = W + "/x", insecure = True)`,
		`kind(file.download, h, url = "`+srv.URL+`/file", dest = W + "/x", insecure = True, via = "target", secret_headers = `+token+`)`,
		`file.stat(h, path = W + "/x").out.exists`)

	b.want(`[(False, 200, "data"), (True, 201, "PUT b", "1T"), "leaked:", (410, "gone away\n")]`,
		`(lambda r: (r.changed, r.out.status, r.out.body))(http.get(url = "`+srv.URL+`/file"))`,
		`(lambda r: (r.changed, r.out.status, r.out.body, r.out.headers["x-seen"]))(http.request(url = "`+srv.URL+`/echo", method = "PUT", body = b"b", headers = {"X-A": "1"}, secret_headers = `+token+`))`,
		`http.get(url = "`+srv.URL+`/away", secret_headers = `+token+`).out.body`,
		`(lambda r: (r.out.status, r.out.body))(http.get(url = "`+srv.URL+`/gone", ok_codes = [410]))`)
	b.want(`[("http_status", True), "too_large", "http", "invalid_argument"]`,
		`(lambda e: (e.kind, e.message.endswith("410 Gone: gone away")))(attempt(http.get, url = "`+srv.URL+`/gone").error)`,
		`kind(http.get, url = "`+srv.URL+`/big")`, `kind(http.get, url = "http://127.0.0.1:1/")`, `kind(http.get, url = "ftp://x/")`)
}

// What changes a system runs in the lab; here, what is refused before.
func TestRefused(t *testing.T) {
	b := newBench(t)
	for _, call := range []string{
		`user.user, h, name = "a b"`, `user.user, h, name = "-x"`, `user.user, h, name = "x", uid = -1`, `user.user, h, name = "x", group = "a:b"`,
		`user.user, h, name = "x", groups = ["ok", ""]`, `user.user, h, name = "x", comment = "a:b"`, `user.group, h, name = ""`,
		`pkg.package, h, name = "--root=/"`, `pkg.package, h, name = "x", version = "1 2"`, `pkg.package, h, name = "x", version = "1", state = "latest"`,
		`service.service, h, name = "../x"`, `service.restart, h, name = "a b"`, `system.hostname, h, name = "a_b"`,
		`facts.gather, h, subsets = ["all"]`, `facts.getent, h, db = "passwd", key = "-s"`,
	} {
		b.want(`["invalid_argument"]`, `kind(`+call+`)`)
	}
}

// What an operation lacks is found before it changes anything.
func TestPreflight(t *testing.T) {
	b := newBench(t)
	if os.Getuid() == 0 {
		t.Skip("root lacks nothing")
	}
	said := func(call string) string {
		return `(lambda e: (e.kind, "_become = True" in e.message))(attempt(` + call + `).error)`
	}
	for _, call := range []string{
		`user.user, h, name = "qb-nobody"`, `user.group, h, name = "qb-nobody"`, `user.user, h, name = "root", shell = "/bin/none"`,
		`system.hostname, h, name = "qb-nobody"`, `file.content, h, path = "/etc/qb-nobody", data = "x"`,
		`file.directory, h, path = "/etc/qb-nobody"`, `file.link, h, path = "/etc/qb-nobody", target = "x"`,
		`file.absent, h, path = "/etc/passwd"`, `file.copy, h, src = "site.star", dest = "/etc/qb-nobody"`,
		`file.download, h, url = "http://127.0.0.1:1/", insecure = True, dest = "/etc/qb-nobody"`, `file.read, h, path = "/etc/shadow"`,
	} {
		want := `[("permission", True)]`
		if strings.HasPrefix(call, "file.read") {
			want = `[("error", False)]`
		}
		b.want(want, said(call))
	}
	b.want(`["precondition"]`, `kind(service.restart, h, name = "qb-nobody")`)
	c := &canned{args: map[string][]string{}, stdin: map[string]string{}, answers: map[string][]string{"file_stat": {"type=absent"}}}
	got, err := b.play(noTools{c}, `(lambda e: (e.kind, e.message))(attempt(file.unpack, h, src = "a.tar.xz", dest = "/x", creates = "/x/y").error)`)
	if err != nil || got != `[("missing_tool", "unpacking a.tar.xz needs tar, which is not installed")]` {
		t.Errorf("%s, %v", got, err)
	}
}

// noTools is a host with nothing installed.
type noTools struct{ *canned }

func (noTools) Features(context.Context, *inventory.Host, []string) (map[string]string, error) {
	return map[string]string{}, nil
}

func TestFacts(t *testing.T) {
	b := newBench(t)
	b.want(`[True, True, True, (True, "root"), False, False, "0", None]`,
		`facts.gather(h, subsets = ["os"]).out.os.kernel != ""`,
		`facts.gather(h, subsets = ["hardware"]).out.hardware.memory_mb > 0`,
		`"/" in [m.path for m in facts.gather(h, subsets = ["mounts", "net"]).out.mounts]`,
		`(lambda r: (r.found, r.fields[0]))(facts.getent(h, db = "passwd", key = "root").out)`,
		`facts.getent(h, db = "passwd", key = "no-such-user").out.found`,
		`facts.gather(h, subsets = ["os"]).changed`,
		`facts.getent(h, db = "group", key = "root").out.fields[2]`,
		`facts.gather(h, subsets = ["hardware"]).out.os`)
	b.want(`[True]`, `conn.ping(h).out.user != ""`)
}
