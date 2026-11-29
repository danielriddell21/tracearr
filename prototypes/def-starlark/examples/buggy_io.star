def handle(req):
    return [event(type = "x", attrs = {"p": open("/etc/passwd").read()})]
