"""The same work as bench.yml, operation by operation."""

load("@op//cmd", "cmd")
load("@op//file", "file")
load("@op//service", "service")
load("@op//user", "user")

PARAMS = params(n = param.int(default = 20, doc = "rounds of the five operations"))

def work(h, n):
    file.directory(h, path = "/opt/bench", _become = True)
    if not file.stat(h, path = "/opt/bench/lines", _become = True).out.exists:
        file.content(h, path = "/opt/bench/lines", data = "", _become = True)
    for i in range(n):
        file.content(h, path = "/opt/bench/file%d" % i, data = "content %d\n" % i, mode = "0640", _become = True)
        file.line(h, path = "/opt/bench/lines", line = "line %d" % i, _become = True)
        user.user(h, name = "deploy", _become = True)
        service.service(h, name = "ssh" if h.name in ["ubuntu", "debian"] else "sshd", state = "started", _become = True)
        cmd.query(h, script = "true", _become = True)

def main(ctx):
    parallel(ctx.inventory.all(), lambda h: work(h, ctx.params.n))
