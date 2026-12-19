# The machines of lab.env, at the same addresses.
group("systemd")
group("openrc")

def machine(name, number, become = "sudo", init = "systemd"):
    host(name, address = "10.247.0.%d" % number, user = "deploy", become = become, groups = [init])

machine("ubuntu", 10)
machine("debian", 11)
machine("alma", 12)
machine("alpine", 13, become = "doas", init = "openrc")
machine("suse", 14)
machine("arch", 15)
