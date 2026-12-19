"""Scores a host against the CIS profile of ComplianceAsCode, with OpenSCAP.

The judge shares nothing with the hardening play: another project wrote the
rules and the checks. The full report goes to the record of the run.
"""

load("@op//cmd", "cmd")
load("@op//file", "file")
load("@op//pkg", "pkg")

PARAMS = params(
    hosts = param.string(default = "host:*", doc = "the hosts to score"),
    level = param.int(default = 2, doc = "CIS level: 1 or 2"),
)

VERSION = "0.1.83"
SHA256 = "9537dee6d6a8e64d4869a5d6b3acb2ed0a2748230ac671c9800bc9304621fd03"
NAME = "scap-security-guide-" + VERSION
DIR = "/var/lib/cis-audit"
CONTENT = DIR + "/ssg-ubuntu2404-ds.xml"

def audit(h, level):
    for name in ["openscap-scanner", "unzip"]:
        pkg.package(h, name = name, _become = True)
    if not file.stat(h, path = CONTENT, _become = True).out.exists:
        file.directory(h, path = DIR, mode = "0700", _become = True)
        file.download(
            h,
            url = "https://github.com/ComplianceAsCode/content/releases/download/v%s/%s.zip" % (VERSION, NAME),
            dest = DIR + "/content.zip",
            sha256 = SHA256,
            via = "target",
            _become = True,
        )
        cmd.ensure(
            h,
            check = 'test -s "$2"',
            script = 'cd "$1" && unzip -q -j content.zip "*/ssg-ubuntu2404-ds.xml" && rm content.zip',
            args = [DIR, CONTENT],
            _become = True,
        )

    # 2: some rules failed, which is an answer
    out = cmd.query(
        h,
        script = """
cd "$1"
# some checks are programs unpacked in /tmp, which a hardened host mounts noexec:
# a /tmp of its own, for this process only
unshare -m sh -c 'mount -t tmpfs tmpfs /tmp && exec "$@"' - \\
	oscap xccdf eval --profile "xccdf_org.ssgproject.content_profile_cis_level$2_server" \\
	--results results.xml --report report.html "$3" 2>/dev/null |
	tr -d '\\r' |
	awk '$1 == "Rule" { sub(/.*content_rule_/, "", $2); r = $2 } $1 == "Result" { print $2, r }'
""",
        args = [DIR, str(level), CONTENT],
        _become = True,
        _timeout = "20m",
    ).out.stdout
    file.fetch(h, path = DIR + "/report.html", _become = True)

    rules = {}
    for line in out.splitlines():
        result, rule = line.split(" ", 1)
        rules.setdefault(result, []).append(rule)
    passed, failed = len(rules.get("pass", [])), sorted(rules.get("fail", []))
    return {
        "passed": passed,
        "failed": failed,
        "unknown": sorted(rules.get("error", []) + rules.get("unknown", [])),
        "score": "%d of %d" % (passed, passed + len(failed)),
    }

def main(ctx):
    assert_(ctx.params.level in [1, 2], "level: want 1 or 2")
    return parallel(ctx.inventory.select(ctx.params.hosts), lambda h: audit(h, ctx.params.level)).values()
