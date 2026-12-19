# Speed, next to Ansible

`run.sh` makes the same changes with quarterback (`bench.star`) and with Ansible (`bench.yml`), on the machines of the lab that have Python. Each host gets 102 operations: 20 rounds of a file, a line in a file, a user, a service and a command that only looks, and two to prepare. The first run changes 42 things on each host, the second nothing.

| | quarterback | Ansible | Ratio |
| --- | --- | --- | --- |
| 1 host, first run | 3.6 s | 31.4 s | 8.8 |
| 1 host, second run | 2.6 s | 30.9 s | 11.7 |
| 5 hosts, first run | 5.6 s | 56.2 s | 10.0 |
| 5 hosts, second run | 4.2 s | 57.2 s | 13.6 |

Measured on 2026-12-19 with ansible-core 2.22.1, pipelining on, 50 forks, no gathering of facts; virtual machines with 2 CPUs on one controller with 16. A flat playbook, without `include_tasks`, took the same time.

What it does not show:

- Work that the host does itself, such as installing packages, takes the same time with both. The more of it, the smaller the ratio.
- The network is local. Over a slow one, both pay for their round trips.
- Ansible waits for all hosts after each task by default; quarterback lets each host go on. This is part of the difference with 5 hosts.
- Mitogen, a third-party accelerator of Ansible, was not tried.
