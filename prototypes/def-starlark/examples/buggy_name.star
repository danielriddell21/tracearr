def title(b):
    return b.get("movie").title

def handle(req):
    return [event(type = "radarr.grab", attrs = {"media.title": title(req.json())})]
