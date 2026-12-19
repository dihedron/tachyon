//go:build lab

package lab

import (
	"archive/tar"
	"compress/gzip"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dihedron/quarterback/internal/inventory"
	"github.com/dihedron/quarterback/internal/lang"
	"github.com/dihedron/quarterback/internal/plugin"
	"github.com/dihedron/quarterback/internal/std"
	"github.com/dihedron/quarterback/pkg/sdk"
	"github.com/dihedron/quarterback/pkg/sdk/sdktest"
)

// TestStd runs every idempotent operation that changes a host twice on each
// family, in containers with an init system: the first run must change
// something, the second nothing (plan M8).
func TestStd(t *testing.T) {
	f := newFixture(t, docker(t, "network", "inspect", "bridge", "-f", "{{(index .IPAM.Config 0).Gateway}}"))
	for _, family := range []string{"debian", "alma", "alpine"} {
		t.Run(family, func(t *testing.T) {
			t.Parallel()
			image := "quarterback-lab-init-" + family
			docker(t, "build", "-q", "-t", image, "-f", "testdata/init-"+family+".Dockerfile", "testdata")
			id := docker(t, "run", "-d", "--label", "quarterback-lab", "--cgroupns=private", "--cap-add", "SYS_ADMIN",
				"--security-opt", "apparmor=unconfined", "--tmpfs", "/run", "--tmpfs", "/run/lock", image)
			defer func() { _ = exec.Command("docker", "rm", "-f", id).Run() }()
			in := func(script string) string { return docker(t, "exec", id, "sh", "-c", script) }
			if family != "alpine" {
				in("umount /etc/hostname") // docker's; hostnamed replaces the file
				in("for i in $(seq 60); do case $(systemctl is-system-running) in running|degraded) exit 0;; esac; sleep 0.5; done; exit 1")
			}
			f.suite(t, family, sdktest.Shell{Argv: []string{"docker", "exec", "-i", id}}, in)
		})
	}
}

// fixture is what the suite needs on the controller.
type fixture struct {
	root, url string // the project, and a server of "data" that the targets reach
	std       *sdk.Plugin
}

func newFixture(t *testing.T, gateway string) *fixture {
	t.Helper()
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "hash"), []byte("$6$salt$wH1sEYaaTZzdlsNu96.j6lPYpR.WZDu/F09FSlQdhN7G27dLwMDF1RN7jL5Pt28Kz6AV0dFazhJalggqCSQrD." /* gitleaks:allow: of a password of the lab */), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(filepath.Join(root, "a.tar.gz"))
	if err != nil {
		t.Fatal(err)
	}
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	_ = tw.WriteHeader(&tar.Header{Name: "app-1.0/bin/app", Mode: 0o755, Size: 2})
	_, _ = io.WriteString(tw, "hi")
	_, _, _ = tw.Close(), gz.Close(), f.Close()

	lis, err := net.Listen("tcp", gateway+":0")
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "data") }))
	_ = srv.Listener.Close()
	srv.Listener = lis
	srv.Start()
	t.Cleanup(srv.Close) // after the parallel subtests
	return &fixture{root: root, url: srv.URL, std: std.Plugin(std.Env{Version: "1.0.0", Root: root, RunDir: t.TempDir()})}
}

// suite runs the operations on one machine; in runs a script there as root, and
// fails the test if the script does.
func (f *fixture) suite(t *testing.T, family string, target sdktest.Target, in func(string) string) {
	t.Helper()
	const sum = "3a6eb0790f39ac87c94f3856b2dd2c5d110e6811602261a9a923d3bb23adc8b7" // of "data"
	in("mkdir /w")
	// some images have it
	if _, err := evaluate(t, f.std, target, f.root, `pkg.package(h, name = "rsync", state = "absent")`); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		call  string
		check string // prints "ok" when the change is there
	}{
		{`file.content(h, path = "/w/a", data = "one\ntwo\n", owner = "nobody", mode = "0640")`, `[ "$(stat -c '%U %a' /w/a)" = "nobody 640" ] && echo ok`},
		{`file.copy(h, src = "hash", dest = "/w/b")`, `[ -s /w/b ] && echo ok`},
		{`file.directory(h, path = "/w/d/e", parents = True, mode = "0750")`, `[ "$(stat -c %a /w/d/e)" = 750 ] && echo ok`},
		{`file.attrs(h, path = "/w/d", mode = "4755", owner = "nobody")`, `[ "$(stat -c '%U %a' /w/d)" = "nobody 4755" ] && echo ok`},
		{`file.link(h, path = "/w/l", target = "d")`, `[ -L /w/l ] && echo ok`},
		{`file.absent(h, path = "/w/l")`, `[ ! -L /w/l ] && echo ok`},
		{`file.absent(h, path = "/w/d", recurse = True)`, `[ ! -e /w/d ] && echo ok`},
		{`file.line(h, path = "/w/a", line = "2", match = "^two")`, `[ "$(tail -n 1 /w/a)" = 2 ] && echo ok`},
		{`file.block(h, path = "/w/a", block = "x\ny")`, `[ "$(wc -l </w/a)" -eq 6 ] && echo ok`},
		{`file.replace(h, path = "/w/a", regex = "^one$", repl = "1")`, `[ "$(stat -c '%U %a' /w/a)$(head -n 1 /w/a)" = "nobody 6401" ] && echo ok`},
		{`file.fetch(h, path = "/w/a", dest = "` + family + `")`, `echo ok`},
		{`file.unpack(h, src = "a.tar.gz", dest = "/w/opt", creates = "/w/opt/bin/app", strip = 1)`, `[ "$(/bin/cat /w/opt/bin/app)" = hi ] && echo ok`},
		{`file.download(h, url = "` + f.url + `", dest = "/w/c", sha256 = "` + sum + `")`, `[ "$(cat /w/c)" = data ] && echo ok`},
		{`file.download(h, url = "` + f.url + `", dest = "/w/t", sha256 = "` + sum + `", via = "target")`, `[ "$(cat /w/t)" = data ] && echo ok`},

		{`user.group(h, name = "ops", gid = 4000)`, `grep -q '^ops:[^:]*:4000:' /etc/group && echo ok`},
		{`user.group(h, name = "extra")`, `grep -q '^extra:' /etc/group && echo ok`},
		{`user.user(h, name = "ann", uid = 4001, group = "ops", groups = ["extra"], shell = "/bin/sh", comment = "Ann B", home = "/home/ann2")`,
			`[ "$(id -u ann) $(id -gn ann)" = "4001 ops" ] && id -nG ann | grep -q extra && [ -d /home/ann2 ] && echo ok`},
		{`user.user(h, name = "ann", groups = [])`, `id -nG ann | grep -q extra || echo ok`},
		{`user.user(h, name = "ann", groups = ["extra"], append = True)`, `id -nG ann | grep -q extra && echo ok`},
		{`user.user(h, name = "ann", password_hash = secret("file:` + f.root + `/hash"))`, `grep -qF 'ann:$6$salt$' /etc/shadow && echo ok`},
		{`user.user(h, name = "svc", system = True, create_home = False)`, `[ "$(id -u svc)" -lt 1000 ] && [ ! -e /home/svc ] && echo ok`},
		{`user.user(h, name = "ann", state = "absent", remove_home = True)`, `grep -q '^ann:' /etc/passwd || [ -e /home/ann2 ] || echo ok`},
		{`user.group(h, name = "extra", state = "absent")`, `grep -q '^extra:' /etc/group || echo ok`},

		{`pkg.package(h, name = "rsync")`, `command -v rsync >/dev/null && echo ok`},
		{`pkg.package(h, name = "rsync", state = "absent")`, `command -v rsync >/dev/null || echo ok`},
		{`pkg.package(h, name = "rsync", state = "latest", update_cache = True)`, `command -v rsync >/dev/null && echo ok`},

		{`service.service(h, name = "lab", state = "started", enabled = True)`, `pgrep -f 'sleep infinit[y]' >/dev/null && echo ok`},
		{`service.service(h, name = "lab", daemon_reload = True)`, `echo ok`},
		{`service.service(h, name = "lab", state = "stopped")`, `pgrep -f 'sleep infinit[y]' >/dev/null || echo ok`},
		{`service.service(h, name = "lab", enabled = False)`, `echo ok`},
		{`system.hostname(h, name = "lab-` + family + `.example.com")`, `[ "$(uname -n)" = lab-` + family + `.example.com ] && echo ok`},
	} {
		t.Run(strings.SplitN(c.call, "(", 2)[0], func(t *testing.T) {
			if strings.Contains(c.call, "daemon_reload") {
				if family == "alpine" {
					t.Skip("for systemd")
				}
				in("echo '# new' >>/etc/systemd/system/lab.service")
			}
			sdktest.Idempotent(t, f.std, target, c.call)
			if got := in(c.check + "; true"); got != "ok" {
				t.Errorf("%s: not there: %q", c.call, got)
			}
		})
	}
	in("rm -rf /w")
	if left := in("ls -A /tmp | grep qb || true"); left != "" {
		t.Errorf("left behind: %s", left)
	}
	t.Log(gathered(t, f.std, target, f.root))
	if family == "alpine" {
		unchanged(t, f, target, in)
	}
}

// unchanged asks BusyBox for what it cannot do: the operation says so before
// it makes the part that it could.
func unchanged(t *testing.T, f *fixture, target sdktest.Target, in func(string) string) {
	t.Helper()
	if in("command -v usermod || true") != "" {
		return // the image has the package shadow
	}
	in("adduser -D bea && addgroup more")
	before := in("cat /etc/passwd /etc/group")
	_, err := evaluate(t, f.std, target, f.root, `user.user(h, name = "bea", groups = ["more"], shell = "/bin/false")`)
	if err == nil || !strings.Contains(err.Error(), "changing the shell of user bea needs usermod, which is not installed: Alpine has it in the package shadow") {
		t.Errorf("%v", err)
	}
	_, err = evaluate(t, f.std, target, f.root, `user.user(h, name = "bea", groups = ["more", "none"])`)
	if err == nil || !strings.Contains(err.Error(), "there is no group none") {
		t.Errorf("%v", err)
	}
	if after := in("cat /etc/passwd /etc/group"); after != before {
		t.Errorf("left half done: %s", after)
	}
}

// gathered runs what only looks, or always changes something.
func gathered(t *testing.T, p *sdk.Plugin, target sdktest.Target, root string) string {
	t.Helper()
	v, err := evaluate(t, p, target, root, "look(h)")
	if err != nil {
		t.Error(err)
	}
	return v
}

// evaluate gives the value of an expression on the host h.
func evaluate(t *testing.T, p *sdk.Plugin, target sdktest.Target, root, expr string) (string, error) {
	t.Helper()
	dir := t.TempDir()
	src := `
load("@op//conn", "conn")
load("@op//facts", "facts")
load("@op//file", "file")
load("@op//pkg", "pkg")
load("@op//service", "service")
load("@op//system", "system")
load("@op//user", "user")

def look(h):
    version = pkg.package(h, name = "rsync").out.version.split("-")[0]
    f = facts.gather(h, subsets = ["os", "hardware", "net", "mounts", "packages", "services"]).out
    assert_(not pkg.package(h, name = "rsync", version = version).changed, "version")
    assert_("rsync" in f.packages, "packages")
    assert_("lab" in f.services, "services: " + str(f.services))
    assert_(f.net.addresses[0].family == "ipv4", "addresses")
    assert_(f.hardware.cpus > 0, "cpus")
    assert_(len(f.mounts) > 0 and f.mounts[0].type != "", "mounts")
    assert_(attempt(pkg.package, h, name = "no-such-package-at-all").error != None, "a package that does not exist")
    assert_(attempt(service.service, h, name = "nope", state = "started").error.kind == "precondition", "a service that does not exist")
    service.service(h, name = "lab", state = "started")
    service.restart(h, name = "lab")
    service.reload(h, name = "lab")
    assert_(service.service(h, name = "lab").out.active, "active")
    service.service(h, name = "lab", state = "stopped")
    assert_(facts.getent(h, db = "services", key = "ssh").out.fields[:1] != ["x"], "getent")
    return [f.os, conn.ping(h).out.user, len(f.packages)]

def main(ctx):
    h = host("a")
    return ` + expr + "\n"
	file := filepath.Join(dir, "site.star")
	if err := os.WriteFile(file, []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	set, err := plugin.Embed(t.Context(), p, plugin.Options{Transport: target, Root: root})
	if err != nil {
		t.Fatal(err)
	}
	defer set.Close()
	l, err := lang.NewLoader(lang.LoaderOptions{Root: dir, Ops: set.Ops})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	prog, err := lang.Load(l, file, "")
	if err != nil {
		t.Fatal(err)
	}
	inv, err := inventory.NewBuilder().Build()
	if err != nil {
		t.Fatal(err)
	}
	v, err := prog.Run(t.Context(), lang.RunOptions{Inventory: inv, Now: time.Now()})
	if err != nil {
		return "", err
	}
	return v.String(), nil
}
