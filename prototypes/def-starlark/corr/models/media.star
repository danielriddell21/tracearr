# Media correlation model (variant B'': correlation written in Starlark too).
#
# Host primitives: state.get/put/delete (persistent JSON KV, namespaced per
# model), new_trace_id(), new_span_id(), export(span_dict).
#
# One "flow" = one (media, attempt) = one trace. A flow is found by any media
# identity key (tmdb/tvdb) and, for download clients, by download.id.
# Shapes chosen (see RESULTS.md):
#   - root media.request opens at the first Overseerr event, or at the first
#     grab when there is no Overseerr request (fixture c);
#   - grab ends at the import that completes it (last episode for packs);
#   - download/import are children of the root;
#   - a failed grab is held (not exported) until the flow's next grab or the
#     root closes, so a late queue poll can still attach its reason;
#   - events for an unknown download.id are parked and replayed at the grab.
load("lib.star", "key", "keys", "span", "close", "add_event", "seen")

MEDIA_KEYS = ["media.tmdb", "media.tvdb"]
ROOT_ATTRS = ["media.type", "media.title", "media.tmdb_id", "media.tvdb_id", "media.imdb_id"]

def find_flow(ev):
    for k in MEDIA_KEYS:
        for v in keys(ev, k):
            fid = state.get("idx/%s=%s" % (k, v))
            if fid:
                return fid
    return None

def flow_by_download(did):
    return state.get("dl/" + did) if did else None

def load_flow(fid):
    return state.get("flow/" + fid) if fid else None

def save(f):
    state.put("flow/" + f["id"], f)

def index(f, ev):
    for k in MEDIA_KEYS:
        for v in keys(ev, k):
            state.put("idx/%s=%s" % (k, v), f["id"])

def new_flow(ev, source):
    """Opens a flow. If the media had a finished flow, this is attempt N+1 and links to it."""
    prev = load_flow(find_flow(ev))
    trace = new_trace_id()
    f = {
        "id": trace,
        "attempt": 1,
        "source": source,
        "root": span(trace, None, "media.request", "SERVER", ev["ts"], {}),
        "grabs": {},       # download.id -> span (open or held)
        "downloads": {},   # download.id -> span
        "done_at": {},     # download.id -> ts of download done
        "open": 0,         # open grabs
    }
    if prev:
        f["attempt"] = prev["attempt"] + 1
        f["root"]["links"].append({"trace_id": prev["root"]["trace_id"], "span_id": prev["root"]["span_id"],
                                   "attrs": {"media.upgrade_reason": "quality_upgrade"}})
        f["root"]["attrs"]["media.upgrade_reason"] = "quality_upgrade"
    f["root"]["attrs"]["media.source"] = source
    index(f, ev)
    return f

def root_attrs(f, ev, overwrite):
    a = f["root"]["attrs"]
    src = ev["attrs"] if overwrite else {k: ev["attrs"][k] for k in ROOT_ATTRS if k in ev["attrs"]}
    for k, v in src.items():
        if overwrite or k not in a:
            a[k] = v

def close_root(f, ts):
    for did, g in f["grabs"].items():
        close(g, None)  # held failed grabs
    f["grabs"] = {}
    f["root"]["attrs"]["media.attempt"] = f["attempt"]
    close(f["root"], ts, "OK")
    f["closed"] = True
    save(f)

# --- handlers -------------------------------------------------------------

def on_request(ev):
    f = load_flow(find_flow(ev))
    if not f or f.get("closed"):
        f = new_flow(ev, "overseerr")
    root_attrs(f, ev, True)
    if ev["type"] in ("overseerr.request.approved", "overseerr.request.auto_approved") and f["root"]["start"] != ev["ts"]:
        add_event(f["root"], "request.approved", ev["ts"], {})
    save(f)

def on_available(ev):
    f = load_flow(find_flow(ev))
    if f and not f.get("closed"):
        close_root(f, ev["ts"])

def on_grab(ev, app):
    did = key(ev, "download.id")
    f = load_flow(find_flow(ev))
    if not f or f.get("closed"):
        f = new_flow(ev, app)
    for d, g in f["grabs"].items():
        close(g, None)  # a held failed grab is superseded by this one
    f["grabs"] = {}
    root_attrs(f, ev, False)
    g = span(f["id"], f["root"]["span_id"], app + ".grab", "CLIENT", ev["ts"], ev["attrs"])
    g["pending_eps"] = keys(ev, "media.episode")
    f["grabs"][did] = g
    f["open"] += 1
    if did:
        state.put("dl/" + did, f["id"])
    save(f)

def park(ev, did):
    p = state.get("park/" + did, [])
    p.append(ev)
    state.put("park/" + did, p)

def on_download(ev):
    did = key(ev, "download.id")
    f = load_flow(flow_by_download(did))
    if not f:
        return park(ev, did)
    t = ev["type"]
    if t.endswith(".queued"):
        f["downloads"][did] = span(f["id"], f["root"]["span_id"], "download.transfer", "CLIENT", ev["ts"], ev["attrs"])
    else:
        d = f["downloads"].pop(did, None) or span(f["id"], f["root"]["span_id"], "download.transfer", "CLIENT", ev["ts"], {})
        d["attrs"].update(ev["attrs"])
        f["done_at"][did] = ev["ts"]
        if t.endswith(".failed"):
            close(d, ev["ts"], "ERROR", ev["attrs"].get("error.type"))
            g = f["grabs"].get(did)
            if g:
                g["end"], g["status"], g["error_type"] = ev["ts"], "ERROR", ev["attrs"].get("error.type")
                f["open"] -= 1  # held: exported when superseded or at root close
        else:
            close(d, ev["ts"], "OK")
    save(f)

def on_import(ev, app):
    did = key(ev, "download.id")
    f = load_flow(flow_by_download(did) or find_flow(ev))
    if not f:
        return park(ev, did)
    g = f["grabs"].get(did)
    start = f["done_at"].get(did) or (g["start"] if g else ev["ts"])
    imp = span(f["id"], f["root"]["span_id"], app + ".import", "INTERNAL", start, ev["attrs"])
    close(imp, ev["ts"], "OK")
    if g:
        eps = [e for e in g["pending_eps"] if e not in keys(ev, "media.episode")]
        g["pending_eps"] = eps
        if not eps:
            close(g, ev["ts"], "OK")
            f["grabs"].pop(did)
            f["open"] -= 1
    if f["open"] == 0 and f["source"] != "overseerr":
        close_root(f, ev["ts"])  # no request to wait for: the attempt ends at import
    else:
        save(f)

def on_queue(ev):
    did = key(ev, "download.id")
    f = load_flow(flow_by_download(did))
    if not f or ev["attrs"].get("queue.status") not in ("failed", "warning"):
        return
    g = f["grabs"].get(did)
    if g:
        add_event(g, "queue.issue", ev["ts"], {k: v for k, v in ev["attrs"].items() if k.startswith("queue.")})
        save(f)

def on_event(ev):
    if seen(ev):
        return
    dispatch(ev)
    if ev["type"].endswith(".grab"):  # replay events that arrived before their grab
        did = key(ev, "download.id")
        parked = state.get("park/" + did, []) if did else []
        state.delete("park/" + did)
        for p in parked:
            dispatch(p)

def dispatch(ev):
    t = ev["type"]
    app = t.split(".")[0]
    if t.startswith("overseerr.request."):
        on_request(ev)
    elif t == "overseerr.media.available":
        on_available(ev)
    elif t.endswith(".grab"):
        on_grab(ev, app)
    elif t.endswith(".import"):
        on_import(ev, app)
    elif ".download." in t:
        on_download(ev)
    elif t.endswith(".queue.item"):
        on_queue(ev)
