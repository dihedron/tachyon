"""Prepares the machines of the lab: what the tests expect to find."""

load("@op//file", "file")
load("@op//pkg", "pkg")

# bsdtar or none on some images
TOOLS = ["tar", "curl", "unzip"]

def main(ctx):
    def tools(h):
        for name in TOOLS:
            pkg.package(h, name = name, _become = True)

    def unit(h):
        file.copy(h, src = "files/lab.service", dest = "/etc/systemd/system/lab.service", _become = True)

    def script(h):
        file.copy(h, src = "files/lab.initd", dest = "/etc/init.d/lab", mode = "0755", _become = True)

    parallel(ctx.inventory.all(), tools)
    parallel(ctx.inventory.group("systemd"), unit)
    parallel(ctx.inventory.group("openrc"), script)
