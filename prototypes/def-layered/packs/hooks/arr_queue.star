# Radarr/Sonarr /api/v3/queue poll response -> one event per record that needs attention.
# Escape hatch 1b (Starlark file hook). Was it needed? No: see packs-alt/radarr.yaml.
ATTENTION_STATES = ("importBlocked", "importFailed", "failedPending", "failed")

def handle(req):
    out = []
    for r in req.body.get("records", []):
        state = r.get("trackedDownloadState", "")
        if r.get("status") != "failed" and state not in ATTENTION_STATES:
            continue
        msgs = []
        for sm in r.get("statusMessages", []):
            msgs.extend(sm.get("messages", []))
        out.append({
            "type": "radarr.queue.issue",
            "id": "radarr:queue:%s:%s:%s" % (r["downloadId"], r.get("status", ""), state),
            "keys": {"download.id": r["downloadId"]},
            "attrs": {
                "queue.status": r.get("status"),
                "queue.tracked_state": state,
                "queue.tracked_status": r.get("trackedDownloadStatus"),
                "error.message": r.get("errorMessage") or "; ".join(msgs),
                "media.download_client_id": r["downloadId"],
                "media.protocol": r.get("protocol"),
            },
        })
    return out
