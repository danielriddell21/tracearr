# Overseerr / Jellyseerr webhook (default JSON template).
load("common.star", "dig", "bearer_ok", "nonzero", "to_int")

TYPES = {
    "MEDIA_PENDING": "overseerr.request.pending",
    "MEDIA_APPROVED": "overseerr.request.approved",
    "MEDIA_AUTO_APPROVED": "overseerr.request.auto_approved",
    "MEDIA_DECLINED": "overseerr.request.declined",
    "MEDIA_AVAILABLE": "overseerr.media.available",
    "MEDIA_FAILED": "overseerr.media.failed",
}

def verify(req):
    return bearer_ok(req, "overseerr")

def requested_seasons(b):
    for x in b.get("extra") or []:
        if x.get("name") == "Requested Seasons":
            return x.get("value")
    return None

def handle(req):
    b = req.json()
    nt = b.get("notification_type", "")
    if nt not in TYPES:
        return []  # TEST_NOTIFICATION, issues, comments ...
    rid = dig(b, "request.request_id")
    mtype = dig(b, "media.media_type")
    return [event(
        type = TYPES[nt],
        id = "overseerr:%s:%s" % (nt, rid),
        keys = {
            "media.tmdb": nonzero(dig(b, "media.tmdbId")),
            "media.tvdb": nonzero(dig(b, "media.tvdbId")),
            "request.id": nonzero(rid),
        },
        attrs = {
            "media.type": mtype,
            "media.title": b.get("subject"),
            "media.tmdb_id": to_int(dig(b, "media.tmdbId")),
            "media.tvdb_id": to_int(dig(b, "media.tvdbId")) if mtype == "tv" else None,
            "media.request_id": rid,
            "media.requested_by": dig(b, "request.requestedBy_username"),
            "media.seasons": requested_seasons(b),
            "media.source": "overseerr",
            # requestedBy_email deliberately NOT copied (PII).
        },
    )]
