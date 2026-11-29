def handle(req):
    return [event(type = "x", keys = {"a": [{"nested": 1}]})]
