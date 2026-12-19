# Quarterback — the lab of virtual machines

Status: built (`test/lab`). It completes the container lab of `make lab`, which stays the quick check.

## 1. Goals

- Run every core operation against whole machines: a real init, a real package manager, a real restart. Containers cannot show `system.reboot`, units that survive it, kernel parameters, mounts or a firewall.
- Cover the families the operations claim to support.
- Be prepared by quarterback itself, so that the lab is also its first user.
- In the end, replace the lab scripts of ligo, veho and similar projects by plays (section 5).

Not goals: a BSD target (B-10), load and soak runs (plan M10).

## 2. The machines

LXD virtual machines, with the images of Ubuntu and of `images.lxd.canonical.com`:

| Name | System | Init | Packages | Escalation |
| --- | --- | --- | --- | --- |
| `ubuntu` | Ubuntu 24.04 | systemd | apt | sudo |
| `debian` | Debian 12 | systemd | apt | sudo |
| `alma` | AlmaLinux 9 | systemd | dnf | sudo |
| `alpine` | Alpine 3.23 | OpenRC | apk | doas |
| `suse` | openSUSE 16.0 | systemd | zypper | sudo |
| `arch` | Arch Linux | systemd | pacman | sudo |

Each has 2 virtual CPUs, 1 GiB of memory, a disk of 5 GiB and a fixed address in 10.247.0.0/24. `lab.env` holds the settings, and the git-ignored `lab.local.env` overrides them.

The pool uses LXD's `dir` driver, which needs no privileges and no block device but stores each disk and each snapshot in full. So only the machines of `LAB_SNAPSHOTS` have one, by default `ubuntu`, which the CIS showcase needs clean each time. `ubuntu` also has an empty second disk of 6 GiB (`LAB_DATA_DISKS`). That makes 41 GiB in all. The preflight asks for that much, and disks are trimmed after each start. Set `LAB_STORAGE_SOURCE` to a directory on a disk with room.

## 3. How it works

`test/lab/lab.sh up` checks the host, makes the LXD objects, starts the machines with cloud-init (user `deploy`, an SSH key made for the lab), runs `prepare.star` and saves the snapshots, named `baseline`. `reset [NAME...]` returns to them, and makes the machines without one again; `test` resets and runs `TestMachines` of `internal/lab`: the same suite as the container lab, and a real restart. `make lab-vms` is `lab.sh test`.

The design is that of the labs of ligo, veho and lxd-spiffe: the fallback for a broken snap wrapper, the tag on LXD objects, the preflight, the snapshots.

## 4. Threat notes

| Threat | Mitigation |
| --- | --- |
| `down` removes something that is not the lab's | Every object carries `user.quarterback-lab=yes`; `down` removes only those, after confirmation |
| A machine in the middle answers for a lab machine | Host keys are read through LXD's agent, not over the network; `known_hosts` is strict |
| The private key of the lab leaks | Made by `up`, mode 0600, in the git-ignored `.state`; it opens the lab machines only |
| The lab fills the disk of the host | The preflight counts every disk and snapshot; disks are trimmed |

## 5. Towards labs written as plays

`lab.sh` is shell because quarterback cannot drive LXD yet. Replacing it, and the scripts of ligo and veho, needs:

1. An `lxd` plugin (backlog B-17): projects, networks, storage pools, profiles, instances (including files and commands through the agent) and snapshots, over LXD's Unix socket, with the tag check of section 4 in the plugin.
2. Hosts that a play creates: `hostset` and `host` exist; what is missing is a trusted host key known only at run time, which the plugin reads through the agent.
3. Confirmation before a destructive step: a required parameter (`-p destroy=quarterback-lab`) does it without a prompt.

Order: the plugin, this lab, then ligo and veho.
