# Shared shape for tracearr's helper scripts (SABnzbd / NZBGet post-processing
# scripts POST {event, download_id, name, category, status, size_bytes, ts}).
load("common.star", "bearer_ok", "nonzero")

def verify_script(req):
    return bearer_ok(req, "script")

def download_events(app, b, ok_status, extra_attrs = {}):
    ev = b.get("event")
    did = nonzero(b.get("download_id"))
    if ev == "queue_added":
        typ, err = app + ".download.queued", None
    elif ev == "post_processed":
        if ok_status(b.get("status") or ""):
            typ, err = app + ".download.done", None
        else:
            typ, err = app + ".download.failed", "download.failed"
    else:
        return []
    attrs = {
        "media.download_client_id": did,
        "media.category": b.get("category"),
        "media.release_title": b.get("name"),
        "download.status": b.get("status"),
        "download.bytes_downloaded": b.get("size_bytes") if ev == "post_processed" else None,
        "error.type": err,
    }
    attrs.update(extra_attrs)
    return [event(type = typ, id = "%s:%s:%s" % (app, ev, did), keys = {"download.id": did}, attrs = attrs)]
