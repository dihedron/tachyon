# The machines of the lab that have Python, which Ansible needs.
def machine(name, number, become = "sudo"):
    host(name, address = "10.247.0.%d" % number, user = "deploy", become = become)
machine("ubuntu", 10)
machine("debian", 11)
machine("alma", 12)
machine("arch", 15)
machine("alpine", 13, become = "doas")
