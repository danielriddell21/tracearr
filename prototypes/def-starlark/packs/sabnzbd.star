load("dlclient.star", "verify_script", "download_events")

def verify(req):
    return verify_script(req)

def handle(req):
    return download_events("sabnzbd", req.json(), lambda s: s == "Completed")
