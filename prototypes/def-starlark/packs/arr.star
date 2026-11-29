# Shared Radarr/Sonarr logic. The two apps send the same envelope; only the
# media block (movie vs series+episodes) differs.
load("common.star", "dig", "basic_ok", "nonzero", "protocol")

def verify_arr(req, secret_name):
    if req.kind == "poll":
        return True  # our own poller, not an inbound request
    return basic_ok(req, secret_name)

def release_attrs(b):
    rel = b.get("release") or {}
    return {
        "media.indexer": rel.get("indexer"),
        "media.release_title": rel.get("releaseTitle"),
        "media.release_group": rel.get("releaseGroup"),
        "media.quality": rel.get("quality"),
        "media.size_bytes": rel.get("size"),
        "media.custom_format_score": dig(b, "customFormatInfo.customFormatScore"),
        "media.download_client": b.get("downloadClient"),
        "media.download_client_id": b.get("downloadId"),
        "media.protocol": protocol(b.get("downloadClientType")),
    }

def file_attrs(f, b):
    mi = f.get("mediaInfo") or {}
    w, h = mi.get("width"), mi.get("height")
    return {
        "media.import_path": f.get("path") or f.get("relativePath"),
        "media.file_size_bytes": f.get("size"),
        "media.codec": mi.get("videoCodec"),
        "media.audio_codec": mi.get("audioCodec"),
        "media.resolution": "%dx%d" % (w, h) if w and h else None,
        "media.quality": f.get("quality"),
        "media.is_upgrade": b.get("isUpgrade", False),
        "media.deleted_files": len(b.get("deletedFiles") or []) or None,
        "media.download_client_id": b.get("downloadId"),
        "media.protocol": protocol(b.get("downloadClientType")),
    }

def merge(*ds):
    out = {}
    for d in ds:
        out.update(d)
    return out

def queue_events(app, b, ids):
    """Poll of GET /api/v3/queue: one event per record. ids(rec) -> (keys)."""
    out = []
    for r in b.get("records") or []:
        out.append(event(
            type = app + ".queue.item",
            id = "",  # polls repeat; the correlator decides what is new
            keys = merge({"download.id": nonzero(r.get("downloadId"))}, ids(r)),
            attrs = {
                "queue.status": r.get("status"),
                "queue.tracked_status": r.get("trackedDownloadStatus"),
                "queue.tracked_state": r.get("trackedDownloadState"),
                "queue.error_message": r.get("errorMessage"),
                "media.download_client_id": r.get("downloadId"),
            },
        ))
    return out
