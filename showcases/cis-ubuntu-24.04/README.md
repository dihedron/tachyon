# CIS hardening of Ubuntu 24.04

A play that hardens Ubuntu 24.04 after the CIS Ubuntu Linux 24.04 LTS Benchmark v1.0.0, server profile, level 1 or 2. It is a benchmark of quarterback as much as an example: a large, real job, scored by a tool that shares nothing with it.

This is not a CIS product and has no certification. It cites the numbers of the recommendations; their text is in the document that CIS publishes.

## Running it

```bash
cd showcases/cis-ubuntu-24.04
quarterback play run -p level=1 site.star                    # level 1
quarterback play run -p level=2 -p reboot=true site.star     # both levels, restarting if needed
quarterback play run -p level=2 audit.star                   # score, with OpenSCAP
```

For every rule of level 2, give it an empty disk and a password for `sudo`:

```bash
export SUDO_PASSWORD=...                                     # at least 14 characters of 4 classes
export SUDO_HASH="$(openssl passwd -6 "$SUDO_PASSWORD")"
quarterback play run -i inventory-password.star -p level=2 -p reboot=true \
  -p disk=/dev/disk/by-id/scsi-0QEMU_QEMU_HARDDISK_lxd_data \
  -p sudo_password_hash=env:SUDO_HASH \
  -p grub_password_hash="$(cat grub.hash)" site.star
```

`inventory.star` and `quarterback.yaml` point to the lab of this repository (`test/lab/lab.sh up`). `quarterback play lint site.star` lists the parameters. Those to decide on:

- `keep`: packages the play would otherwise **remove**, such as `nginx`, `samba` or `rsync`.
- `tcp_ports`: ports to open. The firewall drops everything else, except the SSH port of the connection.
- `ssh_users`: users let in by SSH, besides the one the play connects as.
- `containers`: set it on hosts that run containers; otherwise forwarding goes off and, at level 2, so does overlayfs.
- `grub_password_hash`: the output of `grub-mkpasswd-pbkdf2`. The password protects the editing of boot entries, not a plain start.
- `disk`: an empty disk. `/home` and `/var` move there, each with volumes of its own, and the host restarts at once. Use it on new hosts: what services write to `/var` during the copy can be lost. A disk with anything on it is refused.
- `sudo_password_hash`: a reference to the hash of a password for the user that connects. If the `become_password` of the inventory does not match, the old rules of `sudo` come back after two minutes.

Try it on a copy of the host first. Two effects of level 2 are easy to miss: a host **stops** when the disk of its audit logs is full, as CIS asks, and SSH forwarding is off, which ends its use as a jump host.

## Result

Measured on the Ubuntu virtual machine of the lab (2 virtual CPUs, 1 GiB), with OpenSCAP 1.3.9 and the CIS profiles of ComplianceAsCode 0.1.83:

| | Before | After `level=2` | With `disk` and `sudo_password_hash` too |
| --- | --- | --- | --- |
| Level 1 rules passed | 232 of 343 | 354 of 355 | **368 of 368** |
| Level 2 rules passed (they include level 1) | 241 of 374 | 448 of 456 | **469 of 469** |

The middle column was measured before the play learned to take out unused AppArmor profiles, which accounts for one rule of level 1 and two of level 2. The totals differ because some rules apply only once a package, such as `auditd`, is installed.

| | |
| --- | --- |
| First run, all options | 213 s: 108 operations changed something. The two restarts take 42 s, the database of AIDE 75 s |
| Second run | 10.3 s: 136 operations, 0 changes |

### Next to Ansible

ComplianceAsCode generates an Ansible playbook for the same profile. On the same machine, with ansible-core 2.22.1 and pipelining:

| | quarterback | Ansible |
| --- | --- | --- |
| First run | 185 s without the restart (one disk, no `sudo` password) | 634 s, no restart |
| Second run | 7.2 s, 0 changes | 524 s, 20 changes |
| Level 1 | 354 of 355 | 329 of 356 |
| Level 2 | 448 of 456 | 412 of 457 |

This compares two plays, not two engines. The playbook is generated rule by rule: about 3,400 tasks, many of which look at the same file again. The rule that takes `NOPASSWD` away from `sudo` was skipped, because it would have locked the run out.

## What it leaves to people

The play returns these for each host, under `left_to_people`, if they apply:

- Directories without a file system of their own (1.1.2), without `disk`.
- `sudo` without a password (5.2.4), without `sudo_password_hash`.
- No boot loader password (1.4.1), without `grub_password_hash`.
- AppArmor profiles marked `unconfined` (1.3.1) whose program is installed. Ubuntu ships 90 such profiles, to let single programs create user namespaces, and enforcing one breaks its program. The play takes out those whose program is absent, and puts them back if it is installed later.
- World-writable files, files without an owner, accounts that share a number: listed, not changed.

It sets up nftables and removes ufw: CIS wants one of them, and the profile that scores it expects nftables.

## What it taught about quarterback

Added because of it: `cmd.query`, for a script that only looks, and `cmd.ensure`, for a script that a check makes idempotent. Without them, half of the second run would have counted as changes.

Still missing, in the backlog:

- `_become = True` is written 80 times: a section of a program needs a default for it (B-18).
- A file that can lock people out (sudoers, sshd, nftables) is checked after it is written. It should be checked before it takes the place of the old one (B-19).
- A secret cannot be part of a text, so the hash for GRUB is a plain parameter (B-20).
- `service.service` cannot mask a unit, `pkg.package` takes one package at a time, and `facts.gather` gives no mount options (B-21).
- `cmd.query` and `cmd.ensure` take a script as text only. Longer ones belong in a file of the project, as for `cmd.script` (B-22).
