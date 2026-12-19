//go:build lab

package lab

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dihedron/quarterback/internal/inventory"
	"github.com/dihedron/quarterback/internal/lang"
	"github.com/dihedron/quarterback/internal/remote"
	pluginv1 "github.com/dihedron/quarterback/pkg/plugin/v1"
)

// machine is a target that is always the same host, as root.
type machine struct {
	pool *remote.Pool
	h    *inventory.Host
}

func (m machine) Exec(ctx context.Context, _ *inventory.Host, _ string, r *pluginv1.ExecRequest) (*pluginv1.ExecResponse, error) {
	return m.pool.Exec(ctx, m.h, "root", r)
}

func (m machine) Put(ctx context.Context, _ *inventory.Host, _ string, f *pluginv1.PutHeader, data io.Reader) error {
	return m.pool.Put(ctx, m.h, "root", f, data)
}

func (m machine) Get(ctx context.Context, _ *inventory.Host, _, path string, w io.Writer) error {
	return m.pool.Get(ctx, m.h, "root", path, w)
}

func (m machine) Features(ctx context.Context, _ *inventory.Host, names []string) (map[string]string, error) {
	return m.pool.Features(ctx, m.h, names)
}

// TestMachinesPlay runs the preparation of the lab again, as an operator does:
// nothing is left to change. First in the file: the other test breaks this.
func TestMachinesPlay(t *testing.T) {
	state := os.Getenv("QUARTERBACK_LAB")
	if state == "" {
		t.Skip("run test/lab/lab.sh test")
	}
	c := exec.Command(filepath.Join(state, "quarterback"), "play", "run", "-o", "human", "prepare.star")
	c.Dir = "../../test/lab"
	out, err := c.CombinedOutput()
	if err != nil || strings.Contains(string(out), "\n~ ") {
		t.Errorf("%v\n%s", err, out)
	}
}

// TestMachines runs the operations on the virtual machines of test/lab, over
// SSH: "lab.sh test" resets them first (.specs/quarterback-lab.md).
func TestMachines(t *testing.T) {
	state := os.Getenv("QUARTERBACK_LAB")
	if state == "" {
		t.Skip("run test/lab/lab.sh test")
	}
	inv, err := lang.LoadInventory([]string{"../../test/lab/inventory.star"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	f := newFixture(t, "10.247.0.1")
	for _, h := range inv.All().Hosts() {
		t.Run(h.Name, func(t *testing.T) {
			t.Parallel()
			pool, err := remote.New(remote.Options{RunID: "lab-" + h.Name, Identities: []string{filepath.Join(state, "id_ed25519")}, KnownHosts: []string{filepath.Join(state, "known_hosts")}})
			if err != nil {
				t.Fatal(err)
			}
			defer pool.Close()
			m := machine{pool, h}
			in := func(script string) string {
				r, err := m.Exec(t.Context(), nil, "", &pluginv1.ExecRequest{Name: "lab", Script: script})
				if err != nil || r.GetExitCode() != 0 {
					t.Fatalf("%s: exit code %d, %s, %v", script, r.GetExitCode(), r.GetStderr(), err)
				}
				return strings.TrimSpace(string(r.GetStdout()))
			}
			f.suite(t, h.Name, m, in)

			before := in("cat /proc/sys/kernel/random/boot_id")
			start := time.Now()
			if _, err := evaluate(t, f.std, m, f.root, `system.reboot(h, timeout = "5m").out.seconds`); err != nil {
				t.Fatalf("reboot: %v", err)
			}
			t.Logf("rebooted in %s", time.Since(start).Round(time.Second))
			if after := in("cat /proc/sys/kernel/random/boot_id"); after == before {
				t.Error("it did not reboot")
			}
		})
	}
}
