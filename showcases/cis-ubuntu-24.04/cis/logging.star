"""Section 6, logs and audit: journald, rsyslog, auditd, AIDE."""

load("@op//cmd", "cmd")
load("@op//file", "file")
load("@op//pkg", "pkg")
load("@op//service", "service")
load("//cis/common.star", "conf", "directory", "put", "settings")

AUDITD = {
    "max_log_file": 8,
    "max_log_file_action": "keep_logs",
    "space_left_action": "email",
    "action_mail_acct": "root",
    # CIS wants a host to stop rather than go on without an audit trail
    "admin_space_left_action": "halt",
    "disk_full_action": "halt",
    "disk_error_action": "halt",
}

AUDIT_TOOLS = ["auditctl", "auditd", "ausearch", "aureport", "autrace", "augenrules"]

def logs(h):
    """6.1: journald keeps the logs on disk and passes them to rsyslog."""
    directory(h, "/etc/systemd/journald.conf.d")
    changed = put(h, "/etc/systemd/journald.conf.d/cis.conf", conf("journal", [
        "[Journal]",
        "Storage=persistent",
        "Compress=yes",
        "ForwardToSyslog=yes",
    ]))
    if changed:
        service.restart(h, name = "systemd-journald", _become = True)
    changed = file.line(
        h,
        path = "/etc/rsyslog.conf",
        line = "$FileCreateMode 0640",
        match = "^\\$FileCreateMode\\s",
        _become = True,
    ).changed
    service.service(h, name = "rsyslog", state = "started", enabled = True, _become = True)
    if changed:
        service.restart(h, name = "rsyslog", _become = True)

    # sysstat has a mask of its own for the files it writes every day
    if file.stat(h, path = "/etc/sysstat/sysstat", _become = True).out.exists:
        file.line(h, path = "/etc/sysstat/sysstat", line = "UMASK=0027", match = "^UMASK=", _become = True)

def audit(h):
    """6.2, level 2; returns the reasons to restart."""
    changed = False
    for line, key in [("%s = %s" % (k, v), k) for k, v in AUDITD.items()]:
        changed = file.line(h, path = "/etc/audit/auditd.conf", line = line, match = "^%s\\s*=" % key, _become = True).changed or changed

    # every program that runs as somebody else
    found = cmd.query(
        h,
        script = """
findmnt -rno TARGET,OPTIONS -t ext4,xfs,btrfs | grep -v nosuid | cut -d ' ' -f 1 | while read -r fs; do
	find "$fs" -xdev -perm /6000 -type f
done | sort""",
        _become = True,
        _timeout = "20m",
        _name = "find setuid programs",
    ).out.stdout.splitlines()
    rules = file.copy(h, src = "files/audit.rules", dest = "/etc/audit/rules.d/50-cis.rules", mode = "0600", _become = True).changed
    rules = put(h, "/etc/audit/rules.d/60-cis-privileged.rules", conf("setuid programs", [
        "-a always,exit -F path=%s -F perm=x -F auid>=1000 -F auid!=unset -k privileged" % path
        for path in found
    ]), mode = "0600") or rules
    rules = put(h, "/etc/audit/rules.d/99-finalize.rules", conf("no change until the next start", ["-e 2"]), mode = "0600") or rules
    for path in file.find(h, root = "/etc/audit/rules.d", glob = "*.rules", _become = True).out.paths:
        file.attrs(h, path = path, mode = "0600", _become = True)
    service.service(h, name = "auditd", state = "started", enabled = True, _become = True)
    if changed:
        # systemd may not restart it: the unit refuses
        cmd.run(h, argv = ["auditctl", "--signal", "reload"], _become = True)
    if not rules:
        return []
    cmd.run(h, argv = ["augenrules"], _become = True)
    return ["audit rules"]

def integrity(h, level):
    """6.3: AIDE knows every file; its package brings a daily check."""
    if level > 1:
        file.block(
            h,
            path = "/etc/aide/aide.conf",
            block = "\n".join(["/usr/sbin/%s p+i+n+u+g+s+b+acl+xattrs+sha512" % t for t in AUDIT_TOOLS]),
            _become = True,
        )

    cmd.ensure(
        h,
        check = """
[ -z "$(find /var/log -type f -perm /u+x,g+wx,o+rwx ! -name '[bw]tmp*' ! -name 'lastlog*' -print -quit)" ]""",
        script = "find /var/log -type f ! -name '[bw]tmp*' ! -name 'lastlog*' -exec chmod u-x,g-wx,o-rwx {} +",
        _become = True,
        _name = "modes of the logs",
    )

    # last: it records the files as they are now
    cmd.ensure(
        h,
        check = "test -s /var/lib/aide/aide.db",
        script = "aideinit -y -f; chmod -R g-wx,o-rwx /var/log/aide",
        _become = True,
        _timeout = "1h",
        _name = "AIDE database",
    )
    service.service(h, name = "dailyaidecheck.timer", state = "started", enabled = True, _become = True)

def logging(h, p):
    # all packages first: the rules of the audit name their setuid programs
    for name in ["rsyslog", "aide", "aide-common"] + (["auditd", "audispd-plugins"] if p.level > 1 else []):
        pkg.package(h, name = name, _become = True)
    logs(h)
    return audit(h) if p.level > 1 else []
