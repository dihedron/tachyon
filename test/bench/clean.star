"""Removes what the benchmark leaves."""

load("@op//file", "file")
def main(ctx):
    parallel(ctx.inventory.all(), lambda h: file.absent(h, path = "/opt/bench", recurse = True, _become = True))
