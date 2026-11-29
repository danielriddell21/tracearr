# GitHub PR -> CI -> merge -> deploy, in generic keys only (no media.*).
#   T1: pull_request span (repo+vcs.change) with CI workflow_run children
#   T2: a workflow_run with no PR number is its own trace, linked to the PR
#       root through vcs.merge_sha == head_sha (SHA join); deployments are children.
load("lib.star", "key", "keys", "span", "close", "add_event", "seen")

def pr_id(repo, n):
    return "pr/%s#%s" % (repo, n)

def result(c):
    return "OK" if c in ("success", "neutral", "skipped") else "ERROR"

def merge(s, ev):
    for k, v in ev["attrs"].items():
        s["attrs"][k] = v

def on_pr(ev):
    repo, n = key(ev, "vcs.repo"), key(ev, "vcs.change")
    pid = pr_id(repo, n)
    f = state.get(pid)
    if ev["type"].endswith(".opened") and not f:
        trace = new_trace_id()
        f = span(trace, None, "pull_request #" + n, "SERVER", ev["ts"], ev["attrs"])
        state.put(pid, f)
    elif f and ev["type"].endswith(".closed"):
        merge(f, ev)
        ms = key(ev, "vcs.merge_sha")
        if ms:
            state.put("sha/%s@%s" % (repo, ms), pid)
        close(f, ev["ts"], "OK")
        state.put(pid, f)  # kept: the closed root's ids are needed for links/children

def on_run(ev):
    repo, run = key(ev, "vcs.repo"), key(ev, "cicd.run")
    rid = "run/%s/%s" % (repo, run)
    s = state.get(rid)
    t = ev["type"]
    if t.endswith(".requested") and not s:
        pr = state.get(pr_id(repo, key(ev, "vcs.change"))) if key(ev, "vcs.change") else None
        if pr:
            s = span(pr["trace_id"], pr["span_id"], ev["attrs"]["cicd.pipeline.name"], "INTERNAL", ev["ts"], ev["attrs"])
        else:
            s = span(new_trace_id(), None, ev["attrs"]["cicd.pipeline.name"], "SERVER", ev["ts"], ev["attrs"])
            src = state.get("sha/%s@%s" % (repo, key(ev, "vcs.sha")))
            if src:
                p = state.get(src)
                s["links"].append({"trace_id": p["trace_id"], "span_id": p["span_id"],
                                   "attrs": {"vcs.ref.head.revision": key(ev, "vcs.sha")}})
        state.put(rid, s)
        state.put("sha-run/%s@%s" % (repo, key(ev, "vcs.sha")), rid)
        return
    if not s:
        return
    merge(s, ev)
    if t.endswith(".in_progress"):
        add_event(s, "run.in_progress", ev["ts"], {})
        state.put(rid, s)
    elif t.endswith(".completed"):
        close(s, ev["ts"], result(ev["attrs"].get("cicd.pipeline.result")))
        state.delete(rid)

def on_check_suite(ev):
    rid = state.get("sha-run/%s@%s" % (key(ev, "vcs.repo"), key(ev, "vcs.sha")))
    s = state.get(rid) if rid else None
    if s:  # a check_suite that lands after the run closed has nowhere to go (limitation)
        add_event(s, "check_suite.completed", ev["ts"], {})
        state.put(rid, s)

def on_deployment(ev):
    repo, did = key(ev, "vcs.repo"), key(ev, "deployment.id")
    k = "dep/%s/%s" % (repo, did)
    d = state.get(k)
    if ev["type"].endswith("deployment.created"):
        run = state.get("run/%s/%s" % (repo, key(ev, "cicd.run")))
        trace, parent = (run["trace_id"], run["span_id"]) if run else (new_trace_id(), None)
        d = span(trace, parent, "deploy " + str(ev["attrs"].get("deployment.environment.name")), "INTERNAL", ev["ts"], ev["attrs"])
        state.put(k, d)
    elif d:
        st = ev["attrs"].get("deployment.status")
        merge(d, ev)
        if st in ("succeeded", "failed", "inactive"):
            close(d, ev["ts"], "OK" if st == "succeeded" else "ERROR", "deployment.failed" if st == "failed" else "")
            state.delete(k)
        else:
            add_event(d, "deployment_status." + str(st), ev["ts"], {})
            state.put(k, d)

def on_event(ev):
    if seen(ev):
        return
    t = ev["type"]
    if t.startswith("github.pull_request."):
        on_pr(ev)
    elif t.startswith("github.workflow_run."):
        on_run(ev)
    elif t.startswith("github.check_suite."):
        on_check_suite(ev)
    elif t.startswith("github.deployment"):
        on_deployment(ev)
