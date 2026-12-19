# quarterback

Agentless automation over SSH, scripted in Starlark.

Quarterback runs programs written in a deterministic, always-terminating Starlark dialect on a controller and acts on hosts through plugins: over SSH with nothing but a POSIX `sh` on the target, or against remote APIs. Loops, fan-out across hosts, batching, failure policies and the data passed between tasks are ordinary, visible constructs in the program, not conventions hidden in YAML.

The design is in [`.specs/quarterback-core-engine.md`](.specs/quarterback-core-engine.md). [`showcases/cis-ubuntu-24.04`](showcases/cis-ubuntu-24.04) is a complete play: the CIS hardening of Ubuntu 24.04, with its score.

## Status

Pre-release (0.0.0), being built milestone by milestone ([plan](.specs/quarterback-plan.md)). Done so far: the command line skeleton (`version`, `completion`), secret redaction, the event stream with human, plain and JSON renderers, run records with the `record` commands, the inventory model with host sets and the selection language, the scheduler (parallel, serial, spawn/join, failure policies, limits, deadlines) behind the durability interface, and the language runtime: Starlark modules, `inventory.star`, parameters, the builtins, `play run`, `play lint` and `inventory show`; and the plugin protocol: a Go SDK with a conformance harness (`pkg/sdk`), plugins pinned by hash in `quarterback.lock`, operations on hosts, APIs and the controller, and inventory plugins; and remote execution: SSH with strict host keys, keys, certificates, agent and jump hosts, `sudo` and `doas`, atomic file transfer, a lease that keeps two runs off one host, and `quarterback.yaml`; and the core operations (`cmd`, `file`, `user`, `pkg`, `service`, `facts`, `conn`, `system`, `http`), with a live view of the run on a terminal.

Known limits: there is no check mode yet (plan M9); on Alpine, changing an existing user needs the `shadow` package (B-15); only `env:` and `file:` secrets resolve (backlog B-7); inventory plugins cannot set jump hosts or passwords (B-9); targets are tested on Debian, Ubuntu, AlmaLinux, Alpine, openSUSE and Arch Linux, not yet on a BSD (B-10).

## Build

```bash
make          # lint, then build for the current platform into dist/
make test     # tests with coverage
make lab      # run against real SSH targets in containers (needs docker)
make lab-vms  # the same on virtual machines (needs LXD, see .specs/quarterback-lab.md)
make help     # every target
```

Building needs Go (the version in `go.mod`), [GoReleaser](https://goreleaser.com) v2 and golangci-lint v2.14.

## Usage

```bash
quarterback version        # one line
quarterback version -v     # the build in detail
quarterback version -u     # ask GitHub whether a newer release exists

quarterback play run site.star -p env=prod       # run main(ctx) of site.star; site.star:deploy runs deploy(ctx)
quarterback play run site.star --limit 'group:web' # narrow every selection the play makes
quarterback play run site.star --accept-new-hostkeys # record the SSH keys of hosts not in known_hosts
quarterback play run site.star -o plain           # one line per event; human is the default on a terminal, json is for machines
quarterback play lint site.star                  # load the play and its modules, list its parameters
quarterback inventory show [HOST]                # hosts, groups and merged variables, with their origin
quarterback inventory show -i plugin:NAME        # the hosts an inventory plugin finds; play run takes it too

quarterback config show                          # settings of quarterback.yaml in force, with their origin

quarterback plugin install NAME@VERSION FILE     # install a plugin's binary and pin it in quarterback.lock
quarterback plugin lock [NAME@VERSION...]        # pin installed plugins for this platform
quarterback plugin list                          # pinned plugins, and whether they can start
quarterback operation list                       # operations of the project's plugins
quarterback operation show cmd.run               # arguments and output of an operation

quarterback record list                 # runs recorded in .quarterback/runs, newest first
quarterback record show RUN_ID          # a run's events, as it printed them (-o json for JSON Lines)
quarterback record diff RUN_A RUN_B     # operations whose outcome differs between two runs

quarterback completion bash             # also zsh, fish, powershell
```

### A play

```python
# site.star
load("@op//file", "file")
load("@op//pkg", "pkg")
load("@op//service", "service")

def main(ctx):
    def web(h):
        pkg.package(h, name = "nginx", _become = True)
        conf = file.copy(h, src = "nginx.conf", dest = "/etc/nginx/nginx.conf", _become = True)
        service.service(h, name = "nginx", state = "started", enabled = True, _become = True)
        if conf.changed:
            service.reload(h, name = "nginx", _become = True)
    parallel(ctx.inventory.group("web"), web)
```

A second run changes nothing. `quarterback operation list` names every operation.

### Reaching hosts

Quarterback logs in with the keys in `~/.ssh` or the ssh-agent, as the user named in the inventory, in `quarterback.yaml` or, failing both, the one who runs it. A host must be in `known_hosts`. Nothing is needed on it but `sshd`, a POSIX `sh` and, to become another user, `sudo` or `doas`.

```python
# inventory.star
group("dmz", jump = "bastion", become_password = secret("env:SUDO_PASSWORD"))
host("bastion", address = "203.0.113.7", user = "ops")
host("web-01", address = "10.0.1.11", user = "deploy", become = "sudo", groups = ["dmz"])
```

```yaml
# quarterback.yaml (optional)
forks: 20
ssh:
  identities: [~/.ssh/deploy]
```

## License

MIT; see [LICENSE](LICENSE).
