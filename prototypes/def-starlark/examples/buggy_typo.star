load("common.star", "dig")

def handle(req):
    b = req.json()
    t = b["eventType"]
    return [event(type = "radarr." + t.lower(), keys = {"media.tmdb": dig(b, "movie.tmdbId")}, attrs = {"x": b.get("moviee")["title"]})]
