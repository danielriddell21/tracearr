# NZBGet. download_id is the `drone` PP-param Sonarr/Radarr report (see
# fixtures/README.md divergence 1); NZBID is kept as an attribute only.
load("dlclient.star", "verify_script", "download_events")

def verify(req):
    return verify_script(req)

def handle(req):
    b = req.json()
    return download_events("nzbget", b, lambda s: s.startswith("SUCCESS"),
                           {"nzbget.nzbid": b.get("nzbget_nzbid")})
