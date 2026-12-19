# Quarterback — backlog

Work agreed for after v1. Each item names the spec section that describes it.

| # | Item | Spec | Notes |
| --- | --- | --- | --- |
| B-1 | Durable execution on SQLite: the `dbos` implementation of `Durability`, `play resume` | §12 | Same interface as v1; pure-Go SQLite driver, no cgo |
| B-2 | Durable execution on PostgreSQL | §12 | After B-1; enterprise and HA deployments |
| B-3 | Workload identity with SPIFFE/SPIRE | §15 | Proposal; decide the open question in §14 first |
| B-4 | Windows targets over WinRM | §1 (non-goals) | Transport abstraction leaves room for it |
| B-5 | Trademark check of the name "Quarterback" | §14 | Before any public release |
| B-6 | Lease takeover through `become` | §10, §14 | Only if a sticky `/tmp` proves a problem |
| B-7 | `SecretSource` service in the plugin protocol, with `vault:` and `sops:` as first-party plugins | §4, §9 | Until then, only `env:` and `file:` references resolve |
| B-8 | Distribution of plugins: `plugin install` from a URL or a registry, with signatures | §9 | Today it takes a local file |
| B-9 | `jump`, `password` and `become_password` from inventory plugins | §5, §9 | Today only `inventory.star` sets them |
| B-10 | A BSD target in the lab | §10 | The lab of virtual machines (`quarterback-lab.md`) has no BSD image yet |
| B-13 | Commands that survive a lost connection (`cmd.run(detach=True)`) | §6, §14 | Ansible's `async`; a status file that is polled, bounded by `_timeout` |
| B-14 | `recurse` in `file.attrs`; `file.unpack` of an archive that is on the host already | §6 | Until then, `cmd.run` |
| B-15 | Changing a user where there is no `usermod` (BusyBox), versions with pacman | §6 | Today a preflight refuses, names the package to install and changes nothing |
| B-16 | `@std//text.star` and the other `@std` modules of the assessment | §3 | Editing text in a program |
| B-17 | An `lxd` plugin: projects, networks, pools, instances, snapshots | §9 | Replaces `test/lab/lab.sh`, then the lab scripts of ligo and veho (`quarterback-lab.md` §5) |
| B-18 | A default for `_become` over a part of a program | §6, §8 | The CIS play writes it 80 times; it must stay visible in the program |
| B-19 | `validate` in `file.content` and `file.copy`: a command that judges the new file before it replaces the old one | §6 | `visudo -cf`, `sshd -t -f`, `nft -c -f`: a bad file can lock everybody out |
| B-20 | A secret as part of a text, in `template.render` | §4 | The result would be a secret too |
| B-21 | `masked` in `service.service`, lists of packages in `pkg.package`, mount options in `facts.gather` | §6 | Found by the CIS play |
| B-22 | `src` in `cmd.query` and `cmd.ensure`: scripts in files of the project | §6 | As `cmd.script`; long scripts in Starlark strings need care with escapes |
| B-23 | Showcase: a k3s cluster, after `k3s-ansible` | §3, §6 | Next, after the CIS play for Rocky Linux 9. One node gives a token to the others: secrets between hosts, order between groups |
| B-24 | Showcase: PostgreSQL, after the role `geerlingguy.postgresql` | §3, §6 | Next, after B-23. Databases, users and settings that differ by distribution; it shows what a `postgresql` plugin would need |
