# Shared helpers for packs. load("common.star", "dig", ...)

def dig(d, path, default = None):
    """dig(b, "movie.tmdbId") walks nested dicts; returns default on any miss/None."""
    cur = d
    for part in path.split("."):
        if type(cur) != "dict" or part not in cur or cur[part] == None:
            return default
        cur = cur[part]
    return cur

def bearer_ok(req, secret_name):
    want = secret(secret_name)
    if not want:
        return "secret %r is not configured" % secret_name
    return hmac.equal(req.header("Authorization"), "Bearer " + want)

def basic_ok(req, secret_name):
    """secret is 'user:pass'."""
    want = secret(secret_name)
    if not want:
        return "secret %r is not configured" % secret_name
    return hmac.equal(req.header("Authorization"), "Basic " + base64.encode(want))

def nonzero(v):
    """Ids that the app sends as "", "0" or 0 when unknown become None (= key/attr omitted)."""
    if v == None or v == "" or v == "0" or v == 0:
        return None
    return v

def to_int(v):
    v = nonzero(v)
    return int(v) if v != None else None

USENET = ["sabnzbd", "nzbget", "nzbvortex", "usenetblackhole", "pneumatic"]
TORRENT = ["qbittorrent", "deluge", "transmission", "rtorrent", "utorrent", "flood", "aria2", "torrentblackhole", "vuze"]

def protocol(client_type):
    t = (client_type or "").lower()
    if t in USENET:
        return "usenet"
    if t in TORRENT:
        return "torrent"
    return None
