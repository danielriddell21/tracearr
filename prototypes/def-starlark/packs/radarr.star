# Radarr: webhook (Basic auth) + queue poll.
load("common.star", "dig", "nonzero", "to_int")
load("arr.star", "verify_arr", "release_attrs", "file_attrs", "merge", "queue_events")

def verify(req):
    return verify_arr(req, "arr_basic")

def movie(b):
    m = b.get("movie") or {}
    keys = {
        "media.tmdb": nonzero(m.get("tmdbId")),
        "media.imdb": nonzero(m.get("imdbId")),
        "download.id": nonzero(b.get("downloadId")),
    }
    attrs = {
        "media.type": "movie",
        "media.title": "%s (%d)" % (m.get("title"), m.get("year")) if m.get("year") else m.get("title"),
        "media.tmdb_id": to_int(m.get("tmdbId")),
        "media.imdb_id": nonzero(m.get("imdbId")),
    }
    return keys, attrs

def handle(req):
    b = req.json()
    if req.kind == "poll":
        return queue_events("radarr", b, lambda r: {"radarr.movie_id": r.get("movieId")})
    et = b.get("eventType", "")
    keys, attrs = movie(b)
    if et == "Grab":
        return [event(type = "radarr.grab", id = "radarr:grab:" + b.get("downloadId", ""),
                      keys = keys, attrs = merge(attrs, release_attrs(b)))]
    if et == "Download":
        f = b.get("movieFile") or {}
        return [event(type = "radarr.import", id = "radarr:import:%s:%s" % (b.get("downloadId"), f.get("id")),
                      keys = keys, attrs = merge(attrs, file_attrs(f, b)))]
    if et == "ManualInteractionRequired":
        return [event(type = "radarr.manual", keys = keys, attrs = attrs)]
    return []  # Test, Rename, MovieAdded, Health ... are not part of a flow
