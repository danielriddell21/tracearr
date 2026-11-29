# Sonarr: webhook (Basic auth) + queue poll. A season-pack Grab is ONE event
# carrying one media.episode key per episode (fan-out is the correlator's job).
load("common.star", "dig", "nonzero", "to_int")
load("arr.star", "verify_arr", "release_attrs", "file_attrs", "merge", "queue_events")

def verify(req):
    return verify_arr(req, "arr_basic")

def pad2(n):
    return ("0" + str(n)) if n < 10 else str(n)

def ep_code(e):
    # Starlark's % has no width flags ("%02d" fails), hence pad2.
    return "S" + pad2(e["seasonNumber"]) + "E" + pad2(e["episodeNumber"])

def series(b):
    s = b.get("series") or {}
    eps = b.get("episodes") or []
    keys = {
        "media.tvdb": nonzero(s.get("tvdbId")),
        "media.tmdb": nonzero(s.get("tmdbId")),
        "media.imdb": nonzero(s.get("imdbId")),
        "media.episode": [ep_code(e) for e in eps],
        "download.id": nonzero(b.get("downloadId")),
    }
    attrs = {
        "media.type": "tv",
        "media.title": "%s (%d)" % (s.get("title"), s.get("year")) if s.get("year") else s.get("title"),
        "media.tvdb_id": to_int(s.get("tvdbId")),
        "media.imdb_id": nonzero(s.get("imdbId")),
    }
    return keys, attrs, eps

def handle(req):
    b = req.json()
    if req.kind == "poll":
        return queue_events("sonarr", b, lambda r: {"sonarr.series_id": r.get("seriesId")})
    et = b.get("eventType", "")
    keys, attrs, eps = series(b)
    if et == "Grab":
        attrs["media.episodes"] = [ep_code(e) for e in eps]
        return [event(type = "sonarr.grab", id = "sonarr:grab:" + b.get("downloadId", ""),
                      keys = keys, attrs = merge(attrs, release_attrs(b)))]
    if et == "Download":
        f = b.get("episodeFile") or {}
        if len(eps) == 1:
            attrs["media.season_number"] = eps[0]["seasonNumber"]
            attrs["media.episode_number"] = eps[0]["episodeNumber"]
        return [event(type = "sonarr.import", id = "sonarr:import:%s:%s" % (b.get("downloadId"), f.get("id")),
                      keys = keys, attrs = merge(attrs, file_attrs(f, b)))]
    if et == "ManualInteractionRequired":
        return [event(type = "sonarr.manual", keys = keys, attrs = attrs)]
    return []
