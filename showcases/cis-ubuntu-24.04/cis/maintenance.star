"""Section 7, maintenance: modes of system files, and what a person must judge."""

load("@op//cmd", "cmd")
load("@op//file", "file")

FILES = {
    "/etc/passwd": ("0644", "root"),
    "/etc/passwd-": ("0644", "root"),
    "/etc/group": ("0644", "root"),
    "/etc/group-": ("0644", "root"),
    "/etc/shadow": ("0640", "shadow"),
    "/etc/shadow-": ("0640", "shadow"),
    "/etc/gshadow": ("0640", "shadow"),
    "/etc/gshadow-": ("0640", "shadow"),
    "/etc/shells": ("0644", "root"),
    "/etc/security/opasswd": ("0600", "root"),
}

PARTITIONS = ["/home", "/var", "/var/tmp", "/var/log", "/var/log/audit"]

# Prints one line for each finding. It only looks: a wrong guess about an owner
# or a UID does more harm than the finding.
FINDINGS = """
findmnt -rno TARGET -t ext4,xfs,btrfs | while read -r fs; do
	find "$fs" -xdev -type f -perm -0002 -printf 'world-writable file: %p\\n'
	find "$fs" -xdev -type d -perm -0002 ! -perm -1000 -printf 'world-writable directory without sticky bit: %p\\n'
	find "$fs" -xdev \\( -nouser -o -nogroup \\) -printf 'no owner or group: %p\\n'
done
awk -F: '$3 == 0 && $1 != "root" { print "UID 0: " $1 }' /etc/passwd
awk -F: '$2 == "" { print "no password needed: " $1 }' /etc/shadow
cut -d : -f 3 /etc/passwd | sort | uniq -d | sed 's/^/UID used twice: /'
cut -d : -f 1 /etc/passwd | sort | uniq -d | sed 's/^/user name used twice: /'
cut -d : -f 3 /etc/group | sort | uniq -d | sed 's/^/GID used twice: /'
grep -rlE '^[^#]*NOPASSWD' /etc/sudoers /etc/sudoers.d | sed 's/^/sudo without a password (5.2.4): /'
n=$(aa-status --json | grep -o '"unconfined"' | wc -l)
[ "$n" = 0 ] || echo "AppArmor profiles marked unconfined (1.3.1): $n"
"""

def maintenance(h):
    for path, (mode, group) in FILES.items():
        if file.stat(h, path = path, _become = True).out.exists:
            file.attrs(h, path = path, mode = mode, owner = "root", group = group, _become = True)

    # 7.2.10: nobody else writes or reads the dot files of a user
    cmd.ensure(
        h,
        check = '[ -z "$(awk -F: \'$3 >= 1000 && $3 < 65534 { print $6 }\' /etc/passwd | while read -r d; do find "$d" -maxdepth 1 -type f -name ".*" -perm /0137; done)" ]',
        script = """
awk -F: '$3 >= 1000 && $3 < 65534 { print $6 }' /etc/passwd | while read -r d; do
	find "$d" -maxdepth 1 -type f -name '.*' -exec chmod u-x,g-wx,o-rwx {} +
done""",
        _become = True,
        _name = "modes of the dot files",
    )

def findings(h, p, mounted):
    """What is left to people, one line each."""
    left = ["no file system of its own (1.1.2): " + m for m in PARTITIONS if m not in mounted]
    if not p.grub_password_hash:
        left.append("no boot loader password (1.4.1): set grub_password_hash")
    return left + cmd.query(h, script = FINDINGS, _become = True, _timeout = "20m", _name = "look for what people must judge").out.stdout.splitlines()
