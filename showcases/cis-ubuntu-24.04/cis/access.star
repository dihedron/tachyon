"""Section 5, access: SSH, sudo, PAM, accounts."""

load("@op//cmd", "cmd")
load("@op//file", "file")
load("@op//pkg", "pkg")
load("@op//service", "service")
load("@op//user", "user")
load("//cis/common.star", "conf", "put", "settings")

SSHD = {
    "Banner": "/etc/issue.net",
    "Ciphers": "aes256-gcm@openssh.com,aes128-gcm@openssh.com,aes256-ctr,aes192-ctr,aes128-ctr",
    "ClientAliveInterval": 300,
    "ClientAliveCountMax": 3,
    "HostbasedAuthentication": "no",
    "IgnoreRhosts": "yes",
    "KexAlgorithms": ",".join([
        "sntrup761x25519-sha512@openssh.com",
        "curve25519-sha256",
        "curve25519-sha256@libssh.org",
        "ecdh-sha2-nistp256",
        "ecdh-sha2-nistp384",
        "ecdh-sha2-nistp521",
        "diffie-hellman-group-exchange-sha256",
        "diffie-hellman-group16-sha512",
        "diffie-hellman-group18-sha512",
        "diffie-hellman-group14-sha256",
    ]),
    "LoginGraceTime": 60,
    "LogLevel": "INFO",
    "MACs": "hmac-sha2-512-etm@openssh.com,hmac-sha2-256-etm@openssh.com,hmac-sha2-512,hmac-sha2-256",
    "MaxAuthTries": 4,
    "MaxSessions": 10,
    "MaxStartups": "10:30:60",
    "PermitEmptyPasswords": "no",
    "PermitRootLogin": "no",
    "PermitUserEnvironment": "no",
    "UsePAM": "yes",
}
SSHD_L2 = {"DisableForwarding": "yes", "GSSAPIAuthentication": "no"}

# 5.3.2: profiles of pam-auth-update, which keeps them when packages change
PAM = {
    "cis-faillock": """Name: CIS: lock an account after failed logins
Default: yes
Priority: 1025
Auth-Type: Primary
Auth:
	requisite	pam_faillock.so preauth
Account-Type: Primary
Account:
	required	pam_faillock.so
""",
    "cis-faillock-fail": """Name: CIS: count failed logins
Default: yes
Priority: 0
Auth-Type: Primary
Auth:
	[default=die]	pam_faillock.so authfail
""",
    "cis-pwhistory": """Name: CIS: no password used before
Default: yes
Priority: 1023
Password-Type: Primary
Password:
	requisite	pam_pwhistory.so remember=24 enforce_for_root use_authtok try_first_pass
""",
}

SU_GROUP = "sugroup"

def sshd(h, p):
    """5.1"""
    values = dict(SSHD)
    if p.level > 1:
        values.update(SSHD_L2)

    # the user of this connection is always let in
    values["AllowUsers"] = " ".join(sorted({u: True for u in [h.user] + p.ssh_users}.keys()))
    changed = put(h, "/etc/ssh/sshd_config.d/00-cis.conf", conf("SSH server", settings(values)), mode = "0600")
    for path in ["/etc/ssh/sshd_config"] + file.find(h, root = "/etc/ssh/sshd_config.d", glob = "*.conf", _become = True).out.paths:
        file.attrs(h, path = path, mode = "0600", owner = "root", group = "root", _become = True)
    if changed:
        cmd.query(h, script = "sshd -t", _become = True, _name = "check the configuration of sshd")
        service.reload(h, name = "ssh", _become = True)

def sudo(h):
    """5.2; logged, on a terminal of its own, asking again after 15 minutes."""
    put(h, "/etc/sudoers.d/cis", conf("sudo", [
        "Defaults use_pty",
        'Defaults logfile="/var/log/sudo.log"',
        "Defaults timestamp_timeout=15",
    ]), mode = "0440")
    cmd.query(h, script = "visudo -cq", _become = True, _name = "check sudoers")

    # nobody is in this group, so nobody can use su
    user.group(h, name = SU_GROUP, _become = True)
    file.line(
        h,
        path = "/etc/pam.d/su",
        line = "auth required pam_wheel.so use_uid group=" + SU_GROUP,
        match = "^auth\\s+required\\s+pam_wheel\\.so",
        after = "pam_rootok\\.so",
        _become = True,
    )

def sudo_password(h, ref):
    """5.2.4: sudo asks for a password. If the one of the inventory is wrong, the
    old rules come back by themselves, or nobody could undo this."""
    user.user(h, name = h.user, password_hash = secret(ref), _become = True)
    if cmd.ensure(
        h,
        check = "if grep -rqE '^[^#]*NOPASSWD' /etc/sudoers /etc/sudoers.d; then exit 1; fi",
        script = """
umask 077
tar -C / -cf /root/cis-sudoers.tar etc/sudoers etc/sudoers.d
systemd-run -q --on-active=2min --unit=cis-sudo-undo tar -C / -xpf /root/cis-sudoers.tar
grep -rlE '^[^#]*NOPASSWD' /etc/sudoers /etc/sudoers.d | while read -r f; do
	sed -i -E '/^[^#]/s/NOPASSWD[[:space:]]*:[[:space:]]*//g' "$f"
done
visudo -cq""",
        _become = True,
        _name = "sudo with a password",
    ).changed:
        # it runs only if sudo took the password
        cmd.sh(h, script = "systemctl stop cis-sudo-undo.timer; rm -f /root/cis-sudoers.tar", _become = True, _name = "keep the new rules")

def pam(h, level):
    """5.3"""
    for name in ["libpam-runtime", "libpam-modules", "libpam-pwquality"]:
        pkg.package(h, name = name, _become = True)
    put(h, "/etc/security/pwquality.conf", conf("quality of passwords", [
        "minlen = 14",
        "minclass = 4",
        "dcredit = -1",
        "lcredit = -1",
        "ocredit = -1",
        "ucredit = -1",
        "difok = 2",
        "maxrepeat = 3",
        "maxsequence = 3",
        "dictcheck = 1",
        "enforcing = 1",
        "enforce_for_root",
    ]))
    put(h, "/etc/security/faillock.conf", conf("locking of accounts", ["deny = 4", "unlock_time = 900"] + (
        ["even_deny_root", "root_unlock_time = 60"] if level > 1 else []
    )))
    for name, text in PAM.items():
        put(h, "/usr/share/pam-configs/" + name, text)
    file.replace(h, path = "/usr/share/pam-configs/unix", regex = "(pam_unix\\.so.*) nullok", repl = "$1", _become = True)
    cmd.ensure(
        h,
        check = """
cd /etc/pam.d
grep -q 'pam_faillock.so preauth' common-auth
grep -q 'pam_faillock.so authfail' common-auth
grep -q pam_faillock.so common-account
grep -q pam_pwquality.so common-password
grep -q 'pam_pwhistory.so remember=24 enforce_for_root' common-password
if grep -q nullok common-auth common-password; then exit 1; fi""",
        script = 'DEBIAN_FRONTEND=noninteractive pam-auth-update --package --enable "$@"',
        args = PAM.keys() + ["pwquality", "unix"],
        _become = True,
        _name = "pam-auth-update",
    )

def accounts(h, level):
    """5.4: ages of passwords, idle shells, masks."""
    ages = {"PASS_MAX_DAYS": 365, "PASS_WARN_AGE": 7, "ENCRYPT_METHOD": "YESCRYPT", "UMASK": "027"}
    if level > 1:
        ages["PASS_MIN_DAYS"] = 1
    for k, v in ages.items():
        file.line(h, path = "/etc/login.defs", line = "%s\t%s" % (k, v), match = "^#?\\s*%s\\s" % k, _become = True)
    file.line(h, path = "/etc/default/useradd", line = "INACTIVE=45", match = "^#?\\s*INACTIVE=", _become = True)

    # login.defs is for new users only; an account without a password has no age
    cmd.ensure(
        h,
        check = """
awk -F: -v min="$1" '$2 ~ /^\\$/ && ($5 == "" || $5 > 365 || $4 < min || $7 == "" || $7 > 45) { exit 1 }' /etc/shadow""",
        script = """
awk -F: '$2 ~ /^\\$/ { print $1 }' /etc/shadow | while read -r u; do
	chage --maxdays 365 --mindays "$1" --warndays 7 --inactive 45 "$u"
done""",
        args = [str(1 if level > 1 else 0)],
        _become = True,
        _name = "ages of the passwords there are",
    )
    put(h, "/etc/profile.d/cis.sh", conf("shells", ["umask 027", "TMOUT=900", "readonly TMOUT", "export TMOUT"]))
    file.line(h, path = "/etc/bash.bashrc", line = "umask 027", match = "^umask\\s", _become = True)

def access(h, p):
    sshd(h, p)
    sudo(h)
    pam(h, p.level)
    if p.sudo_password_hash:
        sudo_password(h, p.sudo_password_hash)
    accounts(h, p.level)
