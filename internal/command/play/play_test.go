package play

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dihedron/quarterback/internal/exitcode"
	"github.com/dihedron/quarterback/internal/record"
)

func project(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, src := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(src), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

const inventorySrc = `
group("web", vars = {"env": "prod"})
host("web-01", address = "10.0.0.1", groups = ["web"])
host("web-02", address = "10.0.0.2", groups = ["web"])
host("db-01", vars = {"pw": secret("env:PW")})
`

const siteSrc = `
load("//lib/x.star", "double")

PARAMS = params(n = param.int(default = 1, doc = "how many"), who = param.string())

def main(ctx):
    print("hello " + ctx.params.who)
    return parallel(ctx.inventory.all(), lambda h: double(ctx.params.n)).values()

def broken(ctx):
    fail("on purpose")

def spin(ctx):
    for i in range(1000 * 1000 * 1000 * 1000):
        pass
`

func files() map[string]string {
	return map[string]string{
		"quarterback.lock": "",
		"inventory.star":   inventorySrc,
		"site.star":        siteSrc,
		"lib/x.star":       "def double(n):\n    return 2 * n\n",
	}
}

func newRun(dir, target string, params ...string) *Run {
	c := &Run{Params: params, Timeout: "4h", OpTimeout: "10m", Dir: filepath.Join(dir, ".quarterback", "runs"), Output: "json"}
	c.Args.Play = target
	return c
}

func capture(t *testing.T) *bytes.Buffer {
	t.Helper()
	var out bytes.Buffer
	old := Stdout
	Stdout = &out
	t.Cleanup(func() { Stdout = old })
	return &out
}

func onlyRun(t *testing.T, dir string) record.Summary {
	t.Helper()
	runs, err := record.List(filepath.Join(dir, ".quarterback", "runs"))
	if err != nil || len(runs) != 1 {
		t.Fatalf("runs %v, %v", runs, err)
	}
	return runs[0]
}

func TestRunOK(t *testing.T) {
	dir := project(t, files())
	out := capture(t)
	c := newRun(dir, filepath.Join(dir, "site.star"), "n=21", "who=you")
	c.Limit = "group:web"
	if err := c.Execute(nil); err != nil {
		t.Fatal(err)
	}
	s := onlyRun(t, dir)
	if s.Status != record.StatusOK || s.Play != filepath.Join(dir, "site.star")+":main" || s.Mode != "apply" {
		t.Fatalf("summary %+v", s)
	}
	for _, want := range []string{`"type":"run.start"`, `"msg":"hello you"`, `"main":[42,42]`, `"type":"inventory.built"`, `"limit":"group:web"`} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("missing %s in\n%s", want, out)
		}
	}
	snap, err := os.ReadFile(filepath.Join(dir, ".quarterback", "runs", s.RunID, "inventory.json"))
	if err != nil {
		t.Fatal(err)
	}
	var hosts []map[string]any
	if err := json.Unmarshal(snap, &hosts); err != nil || len(hosts) != 2 {
		t.Fatalf("snapshot %s, %v", snap, err)
	}
	if p, _ := os.ReadFile(filepath.Join(dir, ".quarterback", "runs", s.RunID, "params.json")); !strings.Contains(string(p), `"n": "21"`) {
		t.Fatalf("params snapshot %s", p)
	}
}

func TestRunExitCodes(t *testing.T) {
	for name, tc := range map[string]struct {
		target string
		params []string
		mod    func(*Run)
		files  map[string]string
		code   int
		msg    string
	}{
		"fail":        {target: "site.star:broken", params: []string{"who=x"}, code: exitcode.Failed, msg: "on purpose"},
		"timeout":     {target: "site.star:spin", params: []string{"who=x"}, mod: func(c *Run) { c.Timeout = "50ms"; c.MaxSteps = 1 << 62 }, code: exitcode.Aborted, msg: "run stopped (context deadline exceeded)"},
		"budget":      {target: "site.star:spin", params: []string{"who=x"}, mod: func(c *Run) { c.MaxSteps = 10000 }, code: exitcode.Aborted, msg: "step budget exhausted"},
		"params":      {target: "site.star", code: exitcode.Usage, msg: "parameter who is required"},
		"no entry":    {target: "site.star:nope", params: []string{"who=x"}, code: exitcode.Usage, msg: "no function nope"},
		"bad module":  {target: "site.star", params: []string{"who=x"}, files: map[string]string{"lib/x.star": "def double(\n"}, code: exitcode.Usage, msg: "lib/x.star:2"},
		"inventory":   {target: "site.star", params: []string{"who=x"}, files: map[string]string{"inventory.star": "host(1)\n"}, code: exitcode.Usage, msg: "inventory"},
		"limit":       {target: "site.star", params: []string{"who=x"}, mod: func(c *Run) { c.Limit = "(" }, code: exitcode.Usage, msg: "--limit"},
		"check":       {target: "site.star", mod: func(c *Run) { c.Check = true }, code: exitcode.Usage, msg: "check mode"},
		"param form":  {target: "site.star", params: []string{"who"}, code: exitcode.Usage, msg: "want name=value"},
		"param twice": {target: "site.star", params: []string{"who=a", "who=b"}, code: exitcode.Usage, msg: "given twice"},
		"timeout arg": {target: "site.star", mod: func(c *Run) { c.Timeout = "x" }, code: exitcode.Usage, msg: "--timeout"},
		"op-timeout":  {target: "site.star", mod: func(c *Run) { c.OpTimeout = "0s" }, code: exitcode.Usage, msg: "--op-timeout"},
		"forks":       {target: "site.star", mod: func(c *Run) { c.Forks = new(int) }, code: exitcode.Usage, msg: "--forks 0"},
		"output":      {target: "site.star", mod: func(c *Run) { c.Output = "xml" }, code: exitcode.Usage, msg: "xml"},
		"inv file":    {target: "site.star", mod: func(c *Run) { c.Inventory = []string{"/nonexistent/inv.star"} }, code: exitcode.Usage, msg: "inventory: open"},
	} {
		t.Run(name, func(t *testing.T) {
			fs := files()
			for k, v := range tc.files {
				fs[k] = v
			}
			dir := project(t, fs)
			capture(t)
			c := newRun(dir, filepath.Join(dir, tc.target), tc.params...)
			if tc.mod != nil {
				tc.mod(c)
			}
			err := c.Execute(nil)
			if exitcode.Of(err) != tc.code || !strings.Contains(err.Error(), tc.msg) {
				t.Fatalf("err = %v (exit %d), want exit %d with %q", err, exitcode.Of(err), tc.code, tc.msg)
			}
		})
	}
}

func TestRunRecordDir(t *testing.T) {
	dir := project(t, files())
	capture(t)
	c := newRun(dir, filepath.Join(dir, "site.star"), "who=x")
	c.Dir = filepath.Join(dir, "site.star") // a file
	if err := c.Execute(nil); err == nil {
		t.Fatal("record under a file accepted")
	}
}

func TestSplit(t *testing.T) {
	for in, want := range map[string][2]string{
		"site.star":           {"site.star", "main"},
		"site.star:deploy":    {"site.star", "deploy"},
		`C:\x\site.star`:      {`C:\x\site.star`, "main"},
		"site.star:1x":        {"site.star:1x", "main"},
		"a:b/site.star:entry": {"a:b/site.star", "entry"},
	} {
		var tg Target
		tg.Args.Play = in
		f, e := tg.split()
		if f != want[0] || e != want[1] {
			t.Fatalf("split(%q) = %q, %q", in, f, e)
		}
	}
}

func TestLint(t *testing.T) {
	dir := project(t, files())
	out := capture(t)
	c := &Lint{}
	c.Args.Play = filepath.Join(dir, "site.star")
	if err := c.Execute(nil); err != nil {
		t.Fatal(err)
	}
	want := "//site.star:main: ok\nmodules: //lib/x.star, //site.star\nparam n: int, default 1 (how many)\nparam who: string, required\n"
	if out.String() != want {
		t.Fatalf("lint:\n%s", out)
	}
	c.Args.Play = filepath.Join(dir, "site.star:nope")
	if err := c.Execute(nil); exitcode.Of(err) != exitcode.Usage {
		t.Fatalf("err = %v", err)
	}
	c.Args.Play = filepath.Join(dir, "site.star:PARAMS")
	if err := c.Execute(nil); exitcode.Of(err) != exitcode.Usage || !strings.Contains(err.Error(), "one parameter") {
		t.Fatalf("err = %v", err)
	}
}

// The plays of showcases/ load, with the operations and arguments there are.
func TestShowcases(t *testing.T) {
	plays, err := filepath.Glob("../../../showcases/*/*.star")
	if err != nil || len(plays) == 0 {
		t.Fatalf("no plays: %v", err)
	}
	for _, p := range plays {
		if strings.HasPrefix(filepath.Base(p), "inventory") {
			continue
		}
		capture(t)
		c := &Lint{}
		c.Args.Play = p
		if err := c.Execute(nil); err != nil {
			t.Errorf("%s: %v", p, err)
		}
	}
}
