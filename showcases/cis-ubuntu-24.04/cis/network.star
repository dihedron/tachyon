"""Sections 3 and 4, network: protocols, kernel parameters, firewall."""

load("@op//cmd", "cmd")
load("@op//pkg", "pkg")
load("@op//service", "service")
load("//cis/common.star", "conf", "put", "settings")
load("//cis/setup.star", "block_modules")

SYSCTL = {
    # 1.5
    "kernel.randomize_va_space": 2,
    "kernel.yama.ptrace_scope": 1,
    "fs.suid_dumpable": 0,
    # 3.3
    "net.ipv4.icmp_ignore_bogus_error_responses": 1,
    "net.ipv4.icmp_echo_ignore_broadcasts": 1,
    "net.ipv4.tcp_syncookies": 1,
}

# 3.3, for all interfaces and for new ones
SYSCTL_IPV4 = {
    "accept_redirects": 0,
    "accept_source_route": 0,
    "log_martians": 1,
    "rp_filter": 1,
    "secure_redirects": 0,
    "send_redirects": 0,
}
SYSCTL_IPV6 = {"accept_ra": 0, "accept_redirects": 0, "accept_source_route": 0}

RULES = """#!/usr/sbin/nft -f
# CIS Ubuntu 24.04: firewall. Managed by quarterback.

# only this table: other tables belong to others (containers, VPN)
table inet filter
delete table inet filter

table inet filter {
	chain input {
		type filter hook input priority 0; policy drop;
		iif lo accept
		ip saddr 127.0.0.0/8 counter drop
		ip6 saddr ::1 counter drop
		ct state established,related accept
		ct state invalid drop
		meta l4proto { icmp, ipv6-icmp } accept
		udp dport { 68, 546 } accept comment "DHCP"
		tcp dport { {{range $i, $p := .ports}}{{if $i}}, {{end}}{{$p}}{{end}} } ct state new accept
	}
	chain forward {
		type filter hook forward priority 0; policy {{if .containers}}accept{{else}}drop{{end}};
	}
	chain output {
		type filter hook output priority 0; policy drop;
		oif lo accept
		meta l4proto { tcp, udp, icmp, ipv6-icmp } ct state new,established,related accept
	}
}
"""

# others FILE: the files that set a parameter of FILE too. ufw writes net/ipv4.
OTHERS = """
keys() { sed -n 's/ = .*//p' "$1" | sed 's/[.]/[.\\/]/g'; }
others() {
	for f in /etc/sysctl.conf /etc/sysctl.d/*.conf /etc/ufw/sysctl.conf; do
		[ -f "$f" ] && [ ! -L "$f" ] && [ "$f" != "$1" ] || continue
		if keys "$1" | sed 's/.*/^[[:space:]]*&[[:space:]]*=/' | grep -qEf - "$f"; then echo "$f"; fi
	done
}
"""

def sysctl(h, p):
    values = dict(SYSCTL)
    for scope in ["all", "default"]:
        for k, v in SYSCTL_IPV4.items():
            values["net.ipv4.conf.%s.%s" % (scope, k)] = v
        for k, v in SYSCTL_IPV6.items():
            values["net.ipv6.conf.%s.%s" % (scope, k)] = v
    if not p.containers:
        values["net.ipv4.ip_forward"] = 0
        values["net.ipv6.conf.all.forwarding"] = 0

    # after 99-sysctl.conf, so that this one has the last word
    path = "/etc/sysctl.d/99-z-cis.conf"
    put(h, path, conf("kernel parameters", settings(values, " = ")))
    cmd.ensure(
        h,
        check = OTHERS + 'if others "$@" | grep -q .; then exit 1; fi',
        script = OTHERS + """
others "$@" | while read -r f; do
	for key in $(keys "$1"); do
		sed -i -E "s|^([[:space:]]*$key[[:space:]]*=)|# cis: \\1|" "$f"
	done
done""",
        args = [path],
        _become = True,
        _name = "kernel parameters set elsewhere",
    )
    cmd.ensure(
        h,
        check = """
grep -v '^#' "$1" | while read -r key _ value; do
	[ "$(sysctl -n "$key")" = "$value" ] || exit 1
done""",
        script = 'sysctl -q -p "$1"',
        args = [path],
        _become = True,
        _name = "load kernel parameters",
    )

def firewall(h, p):
    """4: nftables, one firewall and not two; it drops what is not asked for."""
    pkg.package(h, name = "nftables", _become = True)

    # the port of this connection is always open
    ports = sorted({n: True for n in [h.port or 22] + p.tcp_ports}.keys())
    changed = put(h, "/etc/inet-filter.rules", template.render(RULES, ports = ports, containers = p.containers), mode = "0600")
    changed = put(h, "/etc/nftables.conf", """#!/usr/sbin/nft -f
# CIS Ubuntu 24.04: firewall. Managed by quarterback.
include "/etc/inet-filter.rules"
""", mode = "0755") or changed
    cmd.query(h, script = "nft -c -f /etc/nftables.conf", _become = True, _name = "check the rules")
    pkg.package(h, name = "ufw", state = "absent", _become = True)
    service.service(h, name = "nftables", state = "started", enabled = True, _become = True)
    if changed:
        service.reload(h, name = "nftables", _become = True)

def network(h, p):
    if p.level > 1:
        block_modules(h, "protocols", ["dccp", "tipc", "rds", "sctp"])
    sysctl(h, p)
    firewall(h, p)
