# GitHub repository webhooks. HMAC verified in-script (variant B').
load("common.star", "dig")

def verify(req):
    sig = req.header("X-Hub-Signature-256")
    if not sig.startswith("sha256="):
        return "missing X-Hub-Signature-256"
    want = "sha256=" + hmac.sha256(secret("github"), req.body)
    return hmac.equal(sig, want) or "bad signature"

DEPLOY_STATE = {"success": "succeeded", "failure": "failed", "error": "failed",
                "in_progress": "in_progress", "queued": "pending", "pending": "pending", "inactive": "inactive"}

def repo(b):
    return {"vcs.repo": dig(b, "repository.full_name")}, {
        "vcs.repository.url.full": dig(b, "repository.html_url"),
        "vcs.provider.name": "github",
    }

def pr_numbers(items):
    return [str(p["number"]) for p in items or []]

def pull_request(b, keys, attrs):
    pr = b["pull_request"]
    merged = pr.get("merged_at") != None
    keys.update({"vcs.change": str(pr["number"]), "vcs.sha": pr["head"]["sha"]})
    if merged:
        keys["vcs.merge_sha"] = pr.get("merge_commit_sha")
    attrs.update({
        "vcs.change.id": str(pr["number"]),
        "vcs.change.title": pr.get("title"),
        "vcs.change.state": "merged" if merged else pr.get("state"),
        "vcs.ref.head.name": pr["head"]["ref"],
        "vcs.ref.head.revision": pr["head"]["sha"],
        "vcs.ref.base.name": pr["base"]["ref"],
        "vcs.ref.merge.revision": pr.get("merge_commit_sha") if merged else None,
    })

def workflow_run(b, keys, attrs):
    r = b["workflow_run"]
    keys.update({"cicd.run": str(r["id"]), "vcs.sha": r["head_sha"], "vcs.change": pr_numbers(r.get("pull_requests"))})
    attrs.update({
        "cicd.pipeline.name": r.get("name"),
        "cicd.pipeline.run.id": str(r["id"]),
        "cicd.pipeline.run.url.full": r.get("html_url"),
        "cicd.pipeline.run.state": r.get("status"),
        "cicd.pipeline.result": r.get("conclusion"),
        "cicd.pipeline.trigger": r.get("event"),
        "vcs.ref.head.name": r.get("head_branch"),
        "vcs.ref.head.revision": r["head_sha"],
    })

def check_suite(b, keys, attrs):
    cs = b["check_suite"]
    keys.update({"vcs.sha": cs["head_sha"], "vcs.change": pr_numbers(cs.get("pull_requests"))})
    attrs.update({"github.check_suite.id": str(cs["id"]), "github.check_suite.conclusion": cs.get("conclusion"),
                  "github.check_suite.app": dig(cs, "app.slug")})

def deployment(b, keys, attrs):
    d = b["deployment"]
    keys.update({"deployment.id": str(d["id"]), "vcs.sha": d.get("sha"),
                 "cicd.run": str(dig(b, "workflow_run.id", ""))})
    attrs.update({"deployment.id": str(d["id"]), "deployment.environment.name": d.get("environment"),
                  "vcs.ref.head.revision": d.get("sha")})
    ds = b.get("deployment_status")
    if ds:
        attrs["deployment.status"] = DEPLOY_STATE.get(ds.get("state"), ds.get("state"))
        attrs["url.full"] = ds.get("environment_url")

HANDLERS = {"pull_request": pull_request, "workflow_run": workflow_run, "check_suite": check_suite,
            "deployment": deployment, "deployment_status": deployment}

def handle(req):
    ev = req.header("X-GitHub-Event")
    if ev not in HANDLERS:
        return []  # ping, push, star ... (push is redundant with workflow_run here)
    b = req.json()
    keys, attrs = repo(b)
    HANDLERS[ev](b, keys, attrs)
    return [event(
        type = "github.%s.%s" % (ev, b.get("action", "")),
        id = req.header("X-GitHub-Delivery"),
        keys = keys,
        attrs = attrs,
    )]
