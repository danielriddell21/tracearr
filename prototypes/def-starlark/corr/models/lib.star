# Helpers shared by correlation models (host primitives: state, new_*_id, export).

def key(ev, k):
    v = ev["keys"].get(k)
    return v[0] if v else ""

def keys(ev, k):
    return ev["keys"].get(k, [])

def span(trace, parent, name, kind, start, attrs):
    return {"trace_id": trace, "span_id": new_span_id(), "parent_id": parent or "", "name": name,
            "kind": kind, "start": start, "end": start, "status": "UNSET", "error_type": "",
            "attrs": dict(attrs), "events": [], "links": []}

def close(s, ts, status = "OK", err = ""):
    """Finish and export a span. ts=None exports it as it stands (held spans)."""
    if ts != None:
        s["end"] = ts
        s["status"] = status
        s["error_type"] = err or ""
    export(s)

def add_event(s, name, ts, attrs):
    s["events"].append({"name": name, "ts": ts, "attrs": attrs})

def seen(ev):
    """Dedup on the event id (delivery id / content-derived). '' = never dedup."""
    if not ev["id"]:
        return False
    k = "seen/" + ev["id"]
    if state.get(k):
        return True
    state.put(k, 1)
    return False
