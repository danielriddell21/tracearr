#!/usr/bin/env python3
"""Generate prototypes/fixtures/scenarios/*/{events,expected}.json.

Run from anywhere:  python3 prototypes/fixtures/gen/gen_fixtures.py
The JSON files are the source of truth that prototypes read. This script
exists so the fixtures can be regenerated or extended consistently (HMACs,
timestamps, ids). Hand-edits to events.json are fine, but GitHub bodies
must be re-signed (see fixtures/README.md, "Wire bytes and signatures").

Payload shapes follow Radarr v5 / Sonarr v4 webhook payloads
(WebhookGrabPayload / WebhookImportPayload), Overseerr's default webhook
JSON template, tracearr's own scripts/{sabnzbd,nzbget}/tracearr.py, and
GitHub's documented webhook payloads (trimmed: see per-event "note").
"""

import base64
import hashlib
import hmac
import json
import os
from datetime import datetime, timedelta, timezone

ROOT = os.path.normpath(os.path.join(os.path.dirname(__file__), "..", "scenarios"))

# ---- documented test credentials (also in fixtures/README.md) -------------
GITHUB_SECRET = "tracearr-fixture-secret"
OVERSEERR_AUTH = "Bearer overseerr-fixture-token"
ARR_BASIC_USER, ARR_BASIC_PASS = "tracearr", "arr-fixture-pass"
SCRIPT_AUTH = "Bearer script-fixture-token"
SAB_APIKEY = "5ab0f1c2d3e4f5a6b7c8d9e0f1a2b3c4"
SONARR_APIKEY = "50a7700a1b2c3d4e5f60718293a4b5c6"

ARR_BASIC = "Basic " + base64.b64encode(f"{ARR_BASIC_USER}:{ARR_BASIC_PASS}".encode()).decode()


def ts(dt):
    return dt.astimezone(timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")


def iso_py(dt):
    # what the helper scripts produce: datetime.now(timezone.utc).isoformat()
    return dt.astimezone(timezone.utc).isoformat()


def wire(body):
    if isinstance(body, str):
        return body.encode("utf-8")
    return json.dumps(body, separators=(",", ":"), ensure_ascii=False).encode("utf-8")


class Scenario:
    def __init__(self, name, letter, title):
        self.name, self.letter, self.title = name, letter, title
        self.events = []

    def add(self, id_, at, source, kind, body, headers=None, path=None, note=None):
        assert id_ not in [e["id"] for e in self.events], id_
        e = {"id": id_, "at": ts(at), "source": source, "kind": kind}
        if path is not None:
            e["path"] = path
        e["headers"] = headers or {}
        e["body"] = body
        if note:
            e["note"] = note
        self.events.append(e)
        return e

    def dup(self, id_, of, note):
        src = next(e for e in self.events if e["id"] == of)
        e = json.loads(json.dumps(src))
        e["id"] = id_
        e["note"] = note
        self.events.append(e)

    def write(self, expected, md):
        d = os.path.join(ROOT, self.name)
        os.makedirs(d, exist_ok=True)
        ids = {e["id"] for e in self.events}
        check_refs(expected, ids, self.name)
        with open(os.path.join(d, "events.json"), "w") as f:
            json.dump(self.events, f, indent=2, ensure_ascii=False)
            f.write("\n")
        expected = {"scenario": self.name, "letter": self.letter, "title": self.title, **expected}
        with open(os.path.join(d, "expected.json"), "w") as f:
            json.dump(expected, f, indent=2, ensure_ascii=False)
            f.write("\n")
        with open(os.path.join(d, "expected.md"), "w") as f:
            f.write(f"# ({self.letter}) {self.name}: {self.title}\n\n")
            f.write(md.strip() + "\n\n")
            f.write("## Events (delivery order)\n\n| # | id | at (source time) | source | kind |\n|---|---|---|---|---|\n")
            for i, e in enumerate(self.events):
                f.write(f"| {i} | `{e['id']}` | {e['at']} | {e['source']} | {e['kind']} |\n")
            f.write("\n## Expected spans\n\nMachine-readable form: `expected.json`. Summary:\n\n")
            for t in expected.get("traces", []):
                f.write(f"- **{t['id']}** ({t.get('notes', '')})\n")
                for s in t["spans"]:
                    par = s.get("parent") or "(root)"
                    opt = " *(optional)*" if s.get("optional") else ""
                    f.write(f"  - `{s['id']}` {s['name']} [{s['kind']}] parent={par} "
                            f"{s.get('start_event')}→{s.get('end_event')} status={s.get('status')}{opt}\n")
            if expected.get("links"):
                f.write("\nLinks:\n")
                for l in expected["links"]:
                    f.write(f"- {l['from']} → {l['to']} {json.dumps(l.get('attrs', {}))}\n")
            f.write("\nInvariants:\n")
            for inv in expected.get("invariants", []):
                f.write(f"- {inv}\n")
            if expected.get("allowed_variations"):
                f.write("\nAllowed variations (say which one you chose in RESULTS.md):\n")
                for v in expected["allowed_variations"]:
                    f.write(f"- {v}\n")


def check_refs(expected, ids, name):
    for t in expected.get("traces", []):
        for s in t["spans"]:
            for k in ("start_event", "end_event"):
                v = s.get(k)
                assert v is None or v in ids, (name, s["id"], k, v)
            for ev in s.get("events", []):
                assert ev["at_event"] in ids, (name, ev)
    for k in ("dropped_events", "control_events"):
        for v in expected.get(k, []):
            assert v in ids, (name, k, v)


# ---------------------------------------------------------------------------
# App payload builders
# ---------------------------------------------------------------------------

def hdr_overseerr():
    return {"Content-Type": "application/json", "Authorization": OVERSEERR_AUTH,
            "User-Agent": "axios/1.7.7"}


def hdr_radarr():
    return {"Content-Type": "application/json", "Authorization": ARR_BASIC,
            "User-Agent": "Radarr/5.14.0.9383 (ubuntu 22.04)"}


def hdr_sonarr():
    return {"Content-Type": "application/json", "Authorization": ARR_BASIC,
            "User-Agent": "Sonarr/4.0.11.2680 (alpine 3.20.3)"}


def hdr_script():
    return {"Content-Type": "application/json", "Authorization": SCRIPT_AUTH,
            "User-Agent": "Python-urllib/3.12"}


def overseerr(ntype, media, req, status, extra=None):
    movie = media["media_type"] == "movie"
    kind = "Movie" if movie else "Series"
    event = {
        "MEDIA_PENDING": f"New {kind} Request",
        "MEDIA_APPROVED": f"{kind} Request Approved",
        "MEDIA_AUTO_APPROVED": f"{kind} Request Automatically Approved",
        "MEDIA_AVAILABLE": f"{kind} Now Available",
        "MEDIA_FAILED": f"{kind} Request Failed",
    }[ntype]
    return {
        "notification_type": ntype,
        "event": event,
        "subject": media["subject"],
        "message": media["overview"],
        "image": media["image"],
        "media": {
            "media_type": media["media_type"],
            "tmdbId": str(media["tmdbId"]),
            "tvdbId": str(media.get("tvdbId", "")) if media.get("tvdbId") else "",
            "status": status,
            "status4k": "UNKNOWN",
        },
        "request": {
            "request_id": str(req["id"]),
            "requestedBy_email": req["email"],
            "requestedBy_username": req["user"],
            "requestedBy_avatar": f"/avatarproxy/{req['user']}",
            "requestedBy_settings_discordId": "",
            "requestedBy_settings_telegramChatId": "",
        },
        "issue": None,
        "comment": None,
        "extra": extra or [],
    }


def radarr_movie(m):
    return {
        "id": m["id"], "title": m["title"], "year": m["year"],
        "releaseDate": m["releaseDate"], "folderPath": f"/movies/{m['folder']}",
        "tmdbId": m["tmdbId"], "imdbId": m["imdbId"], "overview": m["overview"],
        "genres": m["genres"], "images": [], "tags": [],
        "originalLanguage": {"id": 1, "name": "English"},
    }


def remote_movie(m):
    return {"tmdbId": m["tmdbId"], "imdbId": m["imdbId"], "title": m["title"], "year": m["year"]}


def release(r):
    return {
        "quality": r["quality"], "qualityVersion": 1, "releaseGroup": r["group"],
        "releaseTitle": r["title"], "indexer": r["indexer"], "size": r["size"],
        "customFormatScore": r.get("cfs", 0), "customFormats": r.get("cfs_names", []),
        "languages": [{"id": 1, "name": "English"}], "indexerFlags": r.get("flags", []),
    }


def cf_info(r):
    return {"customFormats": [], "customFormatScore": r.get("cfs", 0)}


def radarr_grab(m, r, client):
    return {
        "movie": radarr_movie(m), "remoteMovie": remote_movie(m), "release": release(r),
        "downloadClient": client["name"], "downloadClientType": client["type"],
        "downloadId": r["download_id"], "customFormatInfo": cf_info(r),
        "eventType": "Grab", "instanceName": "Radarr", "applicationUrl": "",
    }


def media_info(mi):
    return {
        "audioChannels": mi.get("ach", 5.1), "audioCodec": mi.get("acodec", "EAC3 Atmos"),
        "audioLanguages": ["eng"], "height": mi["h"], "width": mi["w"],
        "subtitles": ["eng"], "videoCodec": mi["vcodec"],
        "videoDynamicRange": mi.get("dr", ""), "videoDynamicRangeType": mi.get("drt", ""),
    }


def radarr_download(m, r, client, file, is_upgrade=False, deleted=None):
    body = {
        "movie": radarr_movie(m), "remoteMovie": remote_movie(m),
        "movieFile": {
            "id": file["id"], "relativePath": file["rel"],
            "path": f"/movies/{m['folder']}/{file['rel']}",
            "quality": r["quality"], "qualityVersion": 1, "releaseGroup": r["group"],
            "sceneName": r["title"], "indexerFlags": "0", "size": file["size"],
            "dateAdded": file["dateAdded"], "mediaInfo": media_info(file["mi"]),
        },
        "isUpgrade": is_upgrade,
        "downloadClient": client["name"], "downloadClientType": client["type"],
        "downloadId": r["download_id"], "customFormatInfo": cf_info(r),
        "release": {"releaseTitle": r["title"], "indexer": r["indexer"], "size": r["size"]},
        "eventType": "Download", "instanceName": "Radarr", "applicationUrl": "",
    }
    if deleted:
        body["deletedFiles"] = deleted
    return body


def sonarr_series(s):
    return {
        "id": s["id"], "title": s["title"], "titleSlug": s["slug"], "path": f"/tv/{s['folder']}",
        "tvdbId": s["tvdbId"], "tvMazeId": s["tvMazeId"], "tmdbId": s["tmdbId"],
        "imdbId": s["imdbId"], "type": "standard", "year": s["year"], "genres": s["genres"],
        "images": [], "tags": [], "originalLanguage": {"id": 1, "name": "English"},
    }


def sonarr_ep(s, ep):
    return {
        "id": ep["id"], "episodeNumber": ep["e"], "seasonNumber": ep["s"], "title": ep["title"],
        "overview": "", "airDate": ep["air"], "airDateUtc": ep["air"] + "T02:00:00Z",
        "seriesId": s["id"], "tvdbId": ep["tvdb"],
    }


def sonarr_grab(s, eps, r, client):
    return {
        "series": sonarr_series(s), "episodes": [sonarr_ep(s, e) for e in eps],
        "release": release(r), "downloadClient": client["name"],
        "downloadClientType": client["type"], "downloadId": r["download_id"],
        "customFormatInfo": cf_info(r), "eventType": "Grab", "instanceName": "Sonarr",
        "applicationUrl": "",
    }


def sonarr_download(s, ep, r, client, file):
    return {
        "series": sonarr_series(s), "episodes": [sonarr_ep(s, ep)],
        "episodeFile": {
            "id": file["id"], "relativePath": file["rel"],
            "path": f"/tv/{s['folder']}/{file['rel']}", "quality": r["quality"],
            "qualityVersion": 1, "releaseGroup": r["group"], "sceneName": "",
            "size": file["size"], "dateAdded": file["dateAdded"],
            "languages": [{"id": 1, "name": "English"}], "mediaInfo": media_info(file["mi"]),
        },
        "release": {"releaseTitle": r["title"], "indexer": r["indexer"], "size": r["size"],
                    "releaseType": "seasonPack"},
        "isUpgrade": False, "downloadClient": client["name"],
        "downloadClientType": client["type"], "downloadId": r["download_id"],
        "customFormatInfo": cf_info(r), "eventType": "Download", "instanceName": "Sonarr",
        "applicationUrl": "",
    }


def sab_script(event, nzo, name, cat, size, at, failed=False):
    status = "" if event == "queue_added" else ("Failed" if failed else "Completed")
    return {"event": event, "download_id": nzo, "name": name, "category": cat,
            "status": status, "size_bytes": size, "ts": iso_py(at)}


def nzbget_script(event, drone, nzbid, name, cat, size, at, status=None):
    body = {"event": event, "download_id": drone, "nzbget_nzbid": nzbid, "name": name,
            "category": cat}
    if event == "post_processed":
        body["status"] = status or "SUCCESS/ALL"
    body["size_bytes"] = size
    body["ts"] = iso_py(at)
    return body


SAB = {"name": "SABnzbd", "type": "SABnzbd"}
NZBGET = {"name": "NZBGet", "type": "Nzbget"}
QBIT = {"name": "qBittorrent", "type": "QBittorrent"}

ALICE = {"id": 101, "user": "alice", "email": "alice@example.com"}

# common span attribute key sets (names from internal/spans/schema.go; keys
# marked "proposed" in fixtures/README.md are not in schema.go yet)
ROOT_KEYS = ["media.type", "media.title", "media.attempt"]
REQ_KEYS = ["media.request_id", "media.requested_by", "media.source"]
GRAB_KEYS = ["media.indexer", "media.release_title", "media.release_group", "media.quality",
             "media.size_bytes", "media.download_client", "media.download_client_id",
             "media.protocol"]
DL_KEYS = ["media.download_client_id", "media.category", "download.bytes_downloaded"]
IMPORT_KEYS = ["media.import_path", "media.file_size_bytes", "media.codec"]


def span(id_, name, kind, parent, start, end, status, attrs=None, keys=None, **kw):
    s = {"id": id_, "name": name, "kind": kind, "parent": parent,
         "start_event": start, "end_event": end, "status": status}
    if attrs:
        s["attrs"] = attrs
    if keys:
        s["attr_keys"] = keys
    s.update(kw)
    return s


# ---------------------------------------------------------------------------
# (a) arr-movie-happy
# ---------------------------------------------------------------------------

DUNE = {
    "id": 412, "title": "Dune: Part Two", "year": 2024, "releaseDate": "2024-05-14",
    "folder": "Dune Part Two (2024)", "tmdbId": 693134, "imdbId": "tt15239678",
    "genres": ["Science Fiction", "Adventure"],
    "overview": "Follow the mythic journey of Paul Atreides as he unites with Chani and the Fremen while on a path of revenge against the conspirators who destroyed his family.",
    "subject": "Dune: Part Two (2024)", "media_type": "movie",
    "image": "https://image.tmdb.org/t/p/w600_and_h900_bestv2/1pdfLvkbY9ohJlCjQH2CZjjYVvJ.jpg",
}


def movie_flow(sc, m, req, r, file, t0, restart_after_queue=False, cat="movies"):
    """Overseerr pending/approved -> Radarr Grab -> SAB queue/pp -> Radarr Download -> available."""
    t = t0
    sc.add("req-pending", t, "overseerr", "webhook", overseerr("MEDIA_PENDING", m, req, "PENDING"),
           hdr_overseerr(), "/webhook/overseerr")
    t += timedelta(minutes=7, seconds=3)
    sc.add("req-approved", t, "overseerr", "webhook", overseerr("MEDIA_APPROVED", m, req, "PROCESSING"),
           hdr_overseerr(), "/webhook/overseerr")
    t += timedelta(seconds=38)
    sc.add("grab", t, "radarr", "webhook", radarr_grab(m, r, SAB), hdr_radarr(), "/webhook/radarr")
    t += timedelta(seconds=2)
    sc.add("dl-queued", t, "sabnzbd", "script",
           sab_script("queue_added", r["download_id"], r["title"], cat, r["size"], t + timedelta(milliseconds=412)),
           hdr_script(), "/script/sabnzbd")
    if restart_after_queue:
        t += timedelta(minutes=3)
        sc.add("restart", t, "harness", "control", {"action": "restart"},
               note="Stop the prototype process here and start a new one on the same state dir. "
                    "The download is in flight; the grab span (if held open) is in flight.")
    t += timedelta(minutes=14, seconds=21) - (timedelta(minutes=3) if restart_after_queue else timedelta())
    sc.add("dl-done", t, "sabnzbd", "script",
           sab_script("post_processed", r["download_id"], r["title"], cat, r["size"], t + timedelta(milliseconds=87)),
           hdr_script(), "/script/sabnzbd")
    t += timedelta(minutes=1, seconds=20)
    file = dict(file, dateAdded=ts(t))
    sc.add("import", t, "radarr", "webhook", radarr_download(m, r, SAB, file), hdr_radarr(), "/webhook/radarr")
    t += timedelta(minutes=4, seconds=2)
    sc.add("req-available", t, "overseerr", "webhook", overseerr("MEDIA_AVAILABLE", m, req, "AVAILABLE"),
           hdr_overseerr(), "/webhook/overseerr",
           note="Overseerr sends AVAILABLE after its own media-server scan, i.e. minutes after the import.")


def movie_expected(m, r, req, cat="movies", extra_inv=None, notes=""):
    return {
        "traces": [{
            "id": "T1",
            "notes": "one trace per (movie, attempt)" + notes,
            "spans": [
                span("request", "media.request", "SERVER", None, "req-pending", "req-available", "OK",
                     attrs={"media.type": "movie", "media.tmdb_id": m["tmdbId"], "media.attempt": 1,
                            "media.request_id": str(req["id"]), "media.requested_by": req["user"],
                            "media.source": "overseerr"},
                     keys=ROOT_KEYS + REQ_KEYS + ["media.imdb_id"],
                     events=[{"name": "request.approved", "at_event": "req-approved"}]),
                span("wait", "prowlarr.search", "CLIENT", "request", "req-approved", "grab", "UNSET",
                     optional=True, inferred=True,
                     notes="Today's engine synthesises approval->grab as prowlarr.search. It is mostly queue "
                           "and wait time. If you emit it, mark it inferred (attr tracearr.inferred=true)."),
                span("grab", "radarr.grab", "CLIENT", "request", "grab", "import", "OK",
                     attrs={"media.download_client_id": r["download_id"], "media.protocol": "usenet",
                            "media.indexer": r["indexer"], "media.quality": r["quality"]},
                     keys=GRAB_KEYS + ["media.custom_format_score"]),
                span("download", "download.transfer", "CLIENT", "request", "dl-queued", "dl-done", "OK",
                     parent_alternatives=["grab"],
                     attrs={"media.download_client_id": r["download_id"], "media.category": cat},
                     keys=DL_KEYS),
                span("import", "radarr.import", "INTERNAL", "request", "dl-done", "import", "OK",
                     parent_alternatives=["grab"],
                     keys=IMPORT_KEYS),
            ],
        }],
        "links": [],
        "dropped_events": [],
        "invariants": [
            "Exactly one trace. Every span shares its trace ID and has its expected parent, with no orphans.",
            "Span start and end timestamps come from the events' `at` (source time), not from wall-clock time during replay.",
            "The root has status OK and closes on req-available, not on import.",
            "The download span is correlated by download id (SABnzbd nzo_id) and not by title.",
        ] + (extra_inv or []),
        "allowed_variations": [
            "The grab span can end at dl-done or import. Alternatively, it can be a short span (grab->grab) followed by the download and import spans.",
            "download and import can be children of grab instead of request.",
            "Long-span strategies can emit the root early, as a placeholder or segment, and add a final or closing span later. Describe the strategy in RESULTS.md.",
        ],
    }


def gen_a():
    sc = Scenario("arr-movie-happy", "a", "Overseerr movie request -> Radarr -> SABnzbd -> import")
    r = {"title": "Dune.Part.Two.2024.1080p.AMZN.WEB-DL.DDP5.1.Atmos.H.264-FLUX", "group": "FLUX",
         "indexer": "NZBgeek (Prowlarr)", "quality": "WEBDL-1080p", "size": 11874329600,
         "download_id": "SABnzbd_nzo_x3k9q2vd", "cfs": 1750, "cfs_names": []}
    file = {"id": 3301, "rel": "Dune Part Two (2024) {imdb-tt15239678} [WEBDL-1080p][EAC3 Atmos 5.1][h264]-FLUX.mkv",
            "size": 11869104231, "mi": {"h": 802, "w": 1920, "vcodec": "h264"}}
    movie_flow(sc, DUNE, ALICE, r, file, datetime(2026, 11, 2, 18, 4, 11, tzinfo=timezone.utc))
    sc.write(movie_expected(DUNE, r, ALICE), """
The baseline happy path. Overseerr creates the request and an admin approves it. Radarr searches and
grabs a usenet release and sends it to SABnzbd. The tracearr SAB helper script reports queue and
post-processing. Radarr imports the file, and Overseerr reports AVAILABLE once its media-server scan
picks the file up.

The SAB `nzo_id` is the only key shared by the Radarr and SAB events. The Overseerr events share only
`tmdbId` with Radarr.
""")


# ---------------------------------------------------------------------------
# (b) arr-series-season-pack
# ---------------------------------------------------------------------------

SEVERANCE = {
    "id": 57, "title": "Severance", "slug": "severance", "folder": "Severance (2022)",
    "tvdbId": 371980, "tvMazeId": 44933, "tmdbId": 95396, "imdbId": "tt11280740", "year": 2022,
    "genres": ["Drama", "Mystery", "Science Fiction", "Thriller"],
    "subject": "Severance (2022)", "media_type": "tv",
    "overview": "Mark leads a team of office workers whose memories have been surgically divided between their work and personal lives.",
    "image": "https://image.tmdb.org/t/p/w600_and_h900_bestv2/pPHpeI2X1qEd1CS1SeyrdhZ4qnT.jpg",
}
SEV_S2 = ["Hello, Ms. Cobel", "Goodbye, Mrs. Selvig", "Who Is Alive?", "Woe's Hollow",
          "Trojan's Horse", "Attila", "Chikhai Bardo", "Sweet Vitriol", "The After Hours", "Cold Harbor"]


def gen_b():
    sc = Scenario("arr-series-season-pack", "b",
                  "Overseerr TV season request -> Sonarr season-pack grab -> NZBGet -> 10 per-episode imports")
    s = SEVERANCE
    req = {"id": 102, "user": "bob", "email": "bob@example.com"}
    eps = []
    air = datetime(2025, 1, 17)
    for i, title in enumerate(SEV_S2):
        eps.append({"id": 4100 + i, "s": 2, "e": i + 1, "title": title,
                    "air": (air + timedelta(weeks=i)).strftime("%Y-%m-%d"), "tvdb": 10500000 + i})
    drone = "8f14e45fceea167a5a36dedd4bea2543"
    r = {"title": "Severance.S02.1080p.ATVP.WEB-DL.DDP5.1.H.264-NTb", "group": "NTb",
         "indexer": "DrunkenSlug (Prowlarr)", "quality": "WEBDL-1080p", "size": 38654705664,
         "download_id": drone, "cfs": 1200}
    extra = [{"name": "Requested Seasons", "value": "2"}]
    t = datetime(2026, 11, 5, 20, 31, 2, tzinfo=timezone.utc)
    sc.add("req-pending", t, "overseerr", "webhook",
           overseerr("MEDIA_PENDING", s, req, "PENDING", extra), hdr_overseerr(), "/webhook/overseerr")
    t += timedelta(minutes=22, seconds=40)
    sc.add("req-approved", t, "overseerr", "webhook",
           overseerr("MEDIA_APPROVED", s, req, "PROCESSING", extra), hdr_overseerr(), "/webhook/overseerr")
    t += timedelta(minutes=1, seconds=5)
    sc.add("grab", t, "sonarr", "webhook", sonarr_grab(s, eps, r, NZBGET), hdr_sonarr(), "/webhook/sonarr",
           note="One Grab webhook that lists all 10 episodes. A single downloadId covers the whole pack.")
    t += timedelta(seconds=1)
    sc.add("dl-queued", t, "nzbget", "script",
           nzbget_script("queue_added", drone, "117", r["title"], "tv", r["size"], t + timedelta(milliseconds=230)),
           hdr_script(), "/script/nzbget",
           note="Assumes the helper script sends NZBGet's `drone` PP-parameter (NZBNA_DRONE / NZBPR_drone), "
                "which is what Sonarr reports as downloadId. scripts/nzbget/tracearr.py currently sends NZBID "
                "(here 117, kept as nzbget_nzbid), which would NOT match. See fixtures/README.md.")
    t += timedelta(minutes=41, seconds=12)
    sc.add("dl-done", t, "nzbget", "script",
           nzbget_script("post_processed", drone, "117", r["title"], "tv", r["size"], t + timedelta(milliseconds=95)),
           hdr_script(), "/script/nzbget")
    t += timedelta(seconds=48)
    for i, ep in enumerate(eps):
        t += timedelta(seconds=6 if i else 0, milliseconds=700 * i)
        fsize = 3650000000 + i * 37000000
        file = {"id": 9001 + i,
                "rel": f"Season 02/Severance - S02E{ep['e']:02d} - {ep['title'].replace('?', '')} [WEBDL-1080p][EAC3 5.1][h264]-NTb.mkv",
                "size": fsize, "dateAdded": ts(t), "mi": {"h": 1080, "w": 1920, "vcodec": "h264", "acodec": "EAC3"}}
        sc.add(f"import-e{ep['e']:02d}", t, "sonarr", "webhook", sonarr_download(s, ep, r, NZBGET, file),
               hdr_sonarr(), "/webhook/sonarr",
               note="Sonarr sends one Download webhook per imported episode file." if i == 0 else None)
    t += timedelta(minutes=5, seconds=11)
    sc.add("req-available", t, "overseerr", "webhook",
           overseerr("MEDIA_AVAILABLE", s, req, "AVAILABLE", extra), hdr_overseerr(), "/webhook/overseerr")

    imports = [span(f"import-e{e:02d}", "sonarr.import", "INTERNAL", "request", "dl-done", f"import-e{e:02d}", "OK",
                    attrs={"media.season_number": 2, "media.episode_number": e},
                    keys=IMPORT_KEYS) for e in range(1, 11)]
    exp = {
        "traces": [{
            "id": "T1",
            "notes": "one trace per (series request, attempt); a single season-pack grab and download fan out to 10 episode imports",
            "spans": [
                span("request", "media.request", "SERVER", None, "req-pending", "req-available", "OK",
                     attrs={"media.type": "tv", "media.tvdb_id": s["tvdbId"], "media.attempt": 1,
                            "media.request_id": "102", "media.requested_by": "bob", "media.source": "overseerr",
                            "media.seasons": "2"},
                     keys=ROOT_KEYS + REQ_KEYS,
                     events=[{"name": "request.approved", "at_event": "req-approved"}]),
                span("grab", "sonarr.grab", "CLIENT", "request", "grab", "import-e10", "OK",
                     attrs={"media.download_client_id": drone, "media.protocol": "usenet"},
                     keys=GRAB_KEYS + ["media.episodes"],
                     notes="ONE grab span for the pack. media.episodes lists S02E01..S02E10."),
                span("download", "download.transfer", "CLIENT", "request", "dl-queued", "dl-done", "OK",
                     parent_alternatives=["grab"],
                     attrs={"media.download_client_id": drone, "media.category": "tv"}, keys=DL_KEYS),
            ] + imports,
        }],
        "links": [],
        "dropped_events": [],
        "invariants": [
            "Exactly 1 grab span and exactly 1 download span. The pack is one download and must not produce 10.",
            "Exactly 10 import spans (or 10 episode item spans, see the variations). Each carries season and episode attributes.",
            "No span ends with error, and none is marked superseded. Today's engine closes grab N-1 as superseded, which is bug D8#3.",
            "The root ends at req-available. It does not end at the first or last import.",
            "media.episodes on the grab lists all 10 episodes.",
        ],
        "allowed_variations": [
            "Per-episode item spans (`media.episode` S02E01..E10) under the root. Each has its own import child and links to the shared grab and download spans (fan-in through links). This is the Model B / object-centric shape.",
            "Import spans can be children of grab or of the per-episode item spans.",
            "The grab span can end at dl-done or at the last import.",
        ],
        "proposed_attr_keys": ["media.season_number", "media.episode_number"],
    }
    sc.write(exp, """
Fan-out and fan-in. Overseerr requests season 2 of a series. Sonarr grabs a **season pack**, which is
one Grab webhook listing 10 episodes and carrying one `downloadId`. NZBGet downloads it as a single job.
Sonarr then sends **one Download webhook per episode file** (10 in total), and every one carries the
same `downloadId`. Overseerr sends AVAILABLE once all requested episodes are present.

The keys are `tvdbId` (Overseerr ↔ Sonarr) and `downloadId` = the NZBGet `drone` PP-param
(Sonarr ↔ NZBGet). The Overseerr payload names the requested seasons only through
`extra[name="Requested Seasons"]`.
""")


# ---------------------------------------------------------------------------
# (c) arr-upgrade
# ---------------------------------------------------------------------------

OPP = {
    "id": 377, "title": "Oppenheimer", "year": 2023, "releaseDate": "2023-11-21",
    "folder": "Oppenheimer (2023)", "tmdbId": 872585, "imdbId": "tt15398776",
    "genres": ["Drama", "History"],
    "overview": "The story of J. Robert Oppenheimer's role in the development of the atomic bomb during World War II.",
}


def gen_c():
    sc = Scenario("arr-upgrade", "c",
                  "Radarr-only movie import (no Overseerr), then a quality-upgrade grab and import 5 days later over torrent")
    r1 = {"title": "Oppenheimer.2023.1080p.WEB-DL.DDP5.1.H.264-FLUX", "group": "FLUX",
          "indexer": "NZBgeek (Prowlarr)", "quality": "WEBDL-1080p", "size": 9126805504,
          "download_id": "SABnzbd_nzo_p7w2m4ta", "cfs": 1750}
    r2 = {"title": "Oppenheimer.2023.2160p.UHD.BluRay.REMUX.DV.HDR.HEVC.TrueHD.Atmos.7.1-FGT", "group": "FGT",
          "indexer": "BeyondHD (Prowlarr)", "quality": "Remux-2160p", "size": 87943208960,
          "download_id": "3B1D3F8C2E7A4C6E9F0A1B2C3D4E5F60718293A4", "cfs": 3100,
          "flags": ["G_Internal"]}
    t = datetime(2026, 11, 8, 9, 15, 0, tzinfo=timezone.utc)
    sc.add("grab-1", t, "radarr", "webhook", radarr_grab(OPP, r1, SAB), hdr_radarr(), "/webhook/radarr",
           note="Movie added straight to Radarr (import list), so there is no Overseerr request. The trace root is opened by Radarr.")
    t += timedelta(seconds=3)
    sc.add("dl-queued-1", t, "sabnzbd", "script",
           sab_script("queue_added", r1["download_id"], r1["title"], "movies", r1["size"], t), hdr_script(), "/script/sabnzbd")
    t += timedelta(minutes=11, seconds=40)
    sc.add("dl-done-1", t, "sabnzbd", "script",
           sab_script("post_processed", r1["download_id"], r1["title"], "movies", r1["size"], t), hdr_script(), "/script/sabnzbd")
    t += timedelta(minutes=1, seconds=2)
    f1 = {"id": 2950, "rel": "Oppenheimer (2023) {imdb-tt15398776} [WEBDL-1080p][EAC3 5.1][h264]-FLUX.mkv",
          "size": 9120044032, "dateAdded": ts(t), "mi": {"h": 1080, "w": 1920, "vcodec": "h264", "acodec": "EAC3"}}
    sc.add("import-1", t, "radarr", "webhook", radarr_download(OPP, r1, SAB, f1), hdr_radarr(), "/webhook/radarr")
    t += timedelta(days=5, hours=6, minutes=33, seconds=9)
    sc.add("grab-2", t, "radarr", "webhook", radarr_grab(OPP, r2, QBIT), hdr_radarr(), "/webhook/radarr",
           note="Upgrade grab from an RSS sync. Radarr's Grab payload has NO isUpgrade field (only Download has it), "
                "so an upgrade must be inferred from prior state (the movie was already imported). "
                "internal/source/radarr.go reads isUpgrade on Grab, which is likely always false. "
                "downloadId is the torrent info-hash (uppercase). No download-client events, because there is no qBittorrent helper script.")
    t += timedelta(hours=2, minutes=47, seconds=31)
    f2 = {"id": 3417, "rel": "Oppenheimer (2023) {imdb-tt15398776} [Remux-2160p][DV HDR10][TrueHD Atmos 7.1][HEVC]-FGT.mkv",
          "size": 87911034880, "dateAdded": ts(t),
          "mi": {"h": 2160, "w": 3840, "vcodec": "HEVC", "acodec": "TrueHD Atmos", "dr": "HDR", "drt": "DV HDR10"}}
    deleted = [{"id": 2950, "relativePath": f1["rel"], "path": f"/movies/{OPP['folder']}/{f1['rel']}",
                "quality": "WEBDL-1080p", "qualityVersion": 1, "releaseGroup": "FLUX", "sceneName": r1["title"],
                "indexerFlags": "0", "size": f1["size"], "dateAdded": f1["dateAdded"],
                "mediaInfo": media_info(f1["mi"])}]
    sc.add("import-2", t, "radarr", "webhook",
           radarr_download(OPP, r2, QBIT, f2, is_upgrade=True, deleted=deleted), hdr_radarr(), "/webhook/radarr",
           note="isUpgrade=true and deletedFiles lists the replaced 1080p file.")
    exp = {
        "traces": [
            {"id": "T1", "notes": "attempt 1 (orphan: opened by Radarr, no Overseerr request)",
             "spans": [
                 span("request", "media.request", "SERVER", None, "grab-1", "import-1", "OK",
                      attrs={"media.type": "movie", "media.tmdb_id": 872585, "media.attempt": 1,
                             "media.source": "radarr"}, keys=ROOT_KEYS),
                 span("grab", "radarr.grab", "CLIENT", "request", "grab-1", "import-1", "OK",
                      attrs={"media.download_client_id": r1["download_id"], "media.protocol": "usenet"}, keys=GRAB_KEYS),
                 span("download", "download.transfer", "CLIENT", "request", "dl-queued-1", "dl-done-1", "OK",
                      parent_alternatives=["grab"], keys=DL_KEYS),
                 span("import", "radarr.import", "INTERNAL", "request", "dl-done-1", "import-1", "OK",
                      parent_alternatives=["grab"], keys=IMPORT_KEYS),
             ]},
            {"id": "T2", "notes": "attempt 2: a separate trace that links to T1",
             "spans": [
                 span("request", "media.request", "SERVER", None, "grab-2", "import-2", "OK",
                      attrs={"media.type": "movie", "media.tmdb_id": 872585, "media.attempt": 2,
                             "media.source": "radarr", "media.upgrade_reason": "quality_upgrade"},
                      keys=ROOT_KEYS + ["media.upgrade_reason"]),
                 span("grab", "radarr.grab", "CLIENT", "request", "grab-2", "import-2", "OK",
                      attrs={"media.download_client_id": r2["download_id"], "media.protocol": "torrent",
                             "media.quality": "Remux-2160p"}, keys=GRAB_KEYS),
                 span("download", "download.transfer", "CLIENT", "request", "grab-2", "import-2", "UNSET",
                      optional=True, inferred=True,
                      notes="No client events exist. If you emit a gap-fill span, mark it inferred."),
                 span("import", "radarr.import", "INTERNAL", "request", "grab-2", "import-2", "OK",
                      parent_alternatives=["grab"], keys=IMPORT_KEYS,
                      notes="The start of this span is unknown without client events. Whatever you choose, document it."),
             ]},
        ],
        "links": [{"from": "T2.request", "to": "T1.request", "attrs": {"media.upgrade_reason": "quality_upgrade"},
                   "notes": "The link must carry T1's REAL root span ID, not all zeros (bug D8#7). It must work after a restart between the two attempts."}],
        "dropped_events": [],
        "invariants": [
            "Two traces with different trace IDs. T2's root links to T1's root.",
            "Upgrade detection does not depend on isUpgrade in the Grab payload, because that field is absent.",
            "If IDs are deterministic, attempt 2 must not collide with attempt 1. The attempt or download id is part of the hash input.",
            "Within T2, the torrent protocol is detected from downloadClientType=QBittorrent.",
        ],
        "allowed_variations": [
            "The link can be added to the T2 root, or to a T2 'upgrade' span event plus a link. The link must be present in both backends' API output.",
            "T1 may stay 'open' until T2 starts if your model treats an attempt as ending only at the next one. Explain this.",
        ],
    }
    sc.write(exp, """
Re-runs and attempts. A movie that was added straight to Radarr is grabbed, downloaded and imported
(attempt 1). Five days later an RSS sync finds a 2160p remux. Radarr grabs it over torrent from
qBittorrent and imports it, replacing the 1080p file.

Things to notice:
- No Overseerr event appears anywhere, so the trace root has to be opened by Radarr.
- No download-client events exist for the torrent.
- The upgrade shows only on Download (`isUpgrade`, `deletedFiles`). The Grab payload doesn't mark it.
""")


# ---------------------------------------------------------------------------
# (d) arr-restart-midflow
# ---------------------------------------------------------------------------

FURIOSA = {
    "id": 455, "title": "Furiosa: A Mad Max Saga", "year": 2024, "releaseDate": "2024-06-11",
    "folder": "Furiosa A Mad Max Saga (2024)", "tmdbId": 786892, "imdbId": "tt12037194",
    "genres": ["Action", "Adventure", "Science Fiction"],
    "overview": "As the world fell, young Furiosa is snatched from the Green Place of Many Mothers.",
    "subject": "Furiosa: A Mad Max Saga (2024)", "media_type": "movie",
    "image": "https://image.tmdb.org/t/p/w600_and_h900_bestv2/iADOJ8Zymht2JPMoy3R7xceZprc.jpg",
}


def gen_d():
    sc = Scenario("arr-restart-midflow", "d", "Same as (a) with a process restart while the download is in flight")
    req = {"id": 103, "user": "alice", "email": "alice@example.com"}
    r = {"title": "Furiosa.A.Mad.Max.Saga.2024.1080p.MA.WEB-DL.DDP5.1.Atmos.H.264-FLUX", "group": "FLUX",
         "indexer": "NZBgeek (Prowlarr)", "quality": "WEBDL-1080p", "size": 10522669056,
         "download_id": "SABnzbd_nzo_r8c2fh0e", "cfs": 1750}
    file = {"id": 3302, "rel": "Furiosa A Mad Max Saga (2024) {imdb-tt12037194} [WEBDL-1080p][EAC3 Atmos 5.1][h264]-FLUX.mkv",
            "size": 10519920123, "mi": {"h": 804, "w": 1920, "vcodec": "h264"}}
    movie_flow(sc, FURIOSA, req, r, file, datetime(2026, 11, 9, 21, 12, 44, tzinfo=timezone.utc), restart_after_queue=True)
    exp = movie_expected(FURIOSA, r, req, extra_inv=[
        "Restart (control event): every span is in the SAME trace as before the restart. The root is emitted exactly once, with the trace and span ID that pre-restart children point at (bug D8#1).",
        "download.transfer starts at dl-queued's time, not at the restart time or at dl-done. It is not zero-length (bug D8#2).",
        "No event delivered before the restart produces a duplicate span after it.",
        "The test must restart the process for real (new process, or new engine instance on the same on-disk state). Re-creating only the in-memory structures doesn't count.",
    ], notes="; the restart must be invisible in the output")
    exp["control_events"] = ["restart"]
    sc.write(exp, """
The same shape as (a), with a `{"kind":"control","body":{"action":"restart"}}` marker after the
SAB `queue_added` and before `post_processed`. At the marker the download is in flight, and a model
that holds live spans has the root, grab and download open.

The prototype must persist its state, stop, start again and resume. Its output must be
indistinguishable from (a).
""")


# ---------------------------------------------------------------------------
# (e) arr-out-of-order-dup
# ---------------------------------------------------------------------------

ROBOT = {
    "id": 501, "title": "The Wild Robot", "year": 2024, "releaseDate": "2024-12-24",
    "folder": "The Wild Robot (2024)", "tmdbId": 1184918, "imdbId": "tt29623480",
    "genres": ["Animation", "Science Fiction", "Family"],
    "overview": "After a shipwreck, an intelligent robot called Roz is stranded on an uninhabited island.",
    "subject": "The Wild Robot (2024)", "media_type": "movie",
    "image": "https://image.tmdb.org/t/p/w600_and_h900_bestv2/wTnV3PCVW5O92JMrFvvrRcV39RU.jpg",
}


def gen_e():
    sc = Scenario("arr-out-of-order-dup", "e",
                  "Download-client callback delivered before the Radarr Grab, plus duplicated deliveries and a Test event")
    req = {"id": 104, "user": "carol", "email": "carol@example.com"}
    r = {"title": "The.Wild.Robot.2024.1080p.AMZN.WEB-DL.DDP5.1.Atmos.H.264-FLUX", "group": "FLUX",
         "indexer": "NZBgeek (Prowlarr)", "quality": "WEBDL-1080p", "size": 6979321856,
         "download_id": "SABnzbd_nzo_w1u5ty7z", "cfs": 1750}
    t0 = datetime(2026, 11, 12, 16, 0, 0, tzinfo=timezone.utc)
    sc.add("radarr-test", t0 - timedelta(minutes=30), "radarr", "webhook",
           {"movie": {"id": 1, "title": "Test Title", "year": 1970, "releaseDate": "1970-01-01",
                      "folderPath": "C:\\testpath", "tmdbId": 0, "imdbId": "", "overview": "", "genres": [],
                      "images": [], "tags": []},
            "remoteMovie": {"tmdbId": 1234, "imdbId": "5678", "title": "Test title", "year": 1970},
            "release": {"quality": "Test Quality", "qualityVersion": 1, "releaseGroup": "Test Group",
                        "releaseTitle": "Test Title", "indexer": "Test Indexer", "size": 9999999,
                        "customFormatScore": 0},
            "eventType": "Test", "instanceName": "Radarr", "applicationUrl": ""},
           hdr_radarr(), "/webhook/radarr", note="The 'Test' button in Radarr's Connect settings. It must be dropped.")
    sc.add("req-auto", t0, "overseerr", "webhook",
           overseerr("MEDIA_AUTO_APPROVED", ROBOT, req, "PROCESSING"), hdr_overseerr(), "/webhook/overseerr",
           note="carol has auto-approve, so Overseerr sends no PENDING or APPROVED, only AUTO_APPROVED.")
    tg = t0 + timedelta(seconds=41)
    tq = tg + timedelta(seconds=1, milliseconds=180)
    sc.add("dl-queued", tq, "sabnzbd", "script",
           sab_script("queue_added", r["download_id"], r["title"], "movies", r["size"], tq), hdr_script(), "/script/sabnzbd",
           note="Delivered BEFORE the Radarr Grab although it happened ~1 s AFTER it (source time). Radarr's webhook was "
                "delayed by a slow notification connection ahead of it in Radarr's queue.")
    sc.add("grab", tg, "radarr", "webhook", radarr_grab(ROBOT, r, SAB), hdr_radarr(), "/webhook/radarr",
           note="`at` is earlier than the previous event. Delivery order is file order.")
    sc.dup("grab-dup", "grab",
           "Byte-identical redelivery. Possible causes: two Connect entries pointing at tracearr, or a reverse proxy retrying "
           "after a timeout. Radarr sends no delivery ID, so dedup must use content or semantic keys.")
    td = tg + timedelta(minutes=9, seconds=12)
    sc.add("dl-done", td, "sabnzbd", "script",
           sab_script("post_processed", r["download_id"], r["title"], "movies", r["size"], td), hdr_script(), "/script/sabnzbd")
    sc.dup("dl-done-dup", "dl-done", "The script was retried by hand. Same body, same `ts`.")
    ti = td + timedelta(seconds=58)
    file = {"id": 3360, "rel": "The Wild Robot (2024) {imdb-tt29623480} [WEBDL-1080p][EAC3 Atmos 5.1][h264]-FLUX.mkv",
            "size": 6975112704, "dateAdded": ts(ti), "mi": {"h": 1038, "w": 1920, "vcodec": "h264"}}
    sc.add("import", ti, "radarr", "webhook", radarr_download(ROBOT, r, SAB, file), hdr_radarr(), "/webhook/radarr")
    sc.add("req-available", ti + timedelta(minutes=2, seconds=30), "overseerr", "webhook",
           overseerr("MEDIA_AVAILABLE", ROBOT, req, "AVAILABLE"), hdr_overseerr(), "/webhook/overseerr")
    exp = {
        "traces": [{
            "id": "T1", "notes": "identical shape to (a) despite the delivery order",
            "spans": [
                span("request", "media.request", "SERVER", None, "req-auto", "req-available", "OK",
                     attrs={"media.type": "movie", "media.tmdb_id": 1184918, "media.attempt": 1,
                            "media.request_id": "104", "media.requested_by": "carol"},
                     keys=ROOT_KEYS + REQ_KEYS),
                span("grab", "radarr.grab", "CLIENT", "request", "grab", "import", "OK",
                     attrs={"media.download_client_id": r["download_id"]}, keys=GRAB_KEYS),
                span("download", "download.transfer", "CLIENT", "request", "dl-queued", "dl-done", "OK",
                     parent_alternatives=["grab"], keys=DL_KEYS,
                     notes="Must be correlated. The download arrived before any event carrying its nzo_id had bound it to the movie."),
                span("import", "radarr.import", "INTERNAL", "request", "dl-done", "import", "OK",
                     parent_alternatives=["grab"], keys=IMPORT_KEYS),
            ]}],
        "links": [],
        "dropped_events": ["radarr-test", "grab-dup", "dl-done-dup"],
        "invariants": [
            "Exactly 4 spans (5 if an optional inferred wait span is emitted). The duplicates produce no extra spans, span events or attribute changes.",
            "The grab span starts at grab.at (16:00:41Z), which is earlier than dl-queued.at, even though grab was delivered later.",
            "The download span is a correctly parented member of T1. It is not an orphan, and not a separate trace.",
            "The Test event produces nothing (no trace, no orphan span).",
        ],
        "allowed_variations": [
            "Buffering early events (pending look-back) or deterministic IDs that make the order irrelevant are both fine. Say which one you used and how long the buffer lasts.",
        ],
    }
    sc.write(exp, """
Robustness. Delivery order (file order) differs from source-time order (`at`). The SAB `queue_added`
callback is delivered before the Radarr Grab that caused it. Two deliveries are byte-identical
duplicates. A Radarr "Test" event arrives first. Overseerr sends only `MEDIA_AUTO_APPROVED`.
""")


# ---------------------------------------------------------------------------
# (f) arr-multi-day
# ---------------------------------------------------------------------------

MICKEY = {
    "id": 530, "title": "Mickey 17", "year": 2025, "releaseDate": "2025-04-18",
    "folder": "Mickey 17 (2025)", "tmdbId": 696506, "imdbId": "tt12299608",
    "genres": ["Science Fiction", "Comedy", "Adventure"],
    "overview": "Unlikely hero Mickey Barnes finds himself in the extraordinary circumstance of working for an employer who demands the ultimate commitment to the job: to die, for a living.",
    "subject": "Mickey 17 (2025)", "media_type": "movie",
    "image": "https://image.tmdb.org/t/p/w600_and_h900_bestv2/edKpE9B5qN3e559OuMCLZdW1iBZ.jpg",
}


def gen_f():
    sc = Scenario("arr-multi-day", "f",
                  "Request pending for a day, a failed first download, a re-grab two days later, AVAILABLE on day 4")
    req = {"id": 105, "user": "dave", "email": "dave@example.com"}
    r1 = {"title": "Mickey.17.2025.1080p.WEB-DL.DDP5.1.Atmos.H.264-BYNDR", "group": "BYNDR",
          "indexer": "NZBgeek (Prowlarr)", "quality": "WEBDL-1080p", "size": 8160437862,
          "download_id": "SABnzbd_nzo_a0b1c2d3", "cfs": 1500}
    r2 = {"title": "Mickey.17.2025.1080p.AMZN.WEB-DL.DDP5.1.Atmos.H.264-FLUX", "group": "FLUX",
          "indexer": "DrunkenSlug (Prowlarr)", "quality": "WEBDL-1080p", "size": 8589934592,
          "download_id": "SABnzbd_nzo_e4f5g6h7", "cfs": 1750}
    t = datetime(2026, 11, 14, 6, 12, 9, tzinfo=timezone.utc)
    sc.add("req-pending", t, "overseerr", "webhook", overseerr("MEDIA_PENDING", MICKEY, req, "PENDING"),
           hdr_overseerr(), "/webhook/overseerr")
    t = datetime(2026, 11, 15, 8, 30, 51, tzinfo=timezone.utc)
    sc.add("req-approved", t, "overseerr", "webhook", overseerr("MEDIA_APPROVED", MICKEY, req, "PROCESSING"),
           hdr_overseerr(), "/webhook/overseerr", note="Admin approves the next morning, about 26 h later.")
    t += timedelta(seconds=44)
    sc.add("grab-1", t, "radarr", "webhook", radarr_grab(MICKEY, r1, SAB), hdr_radarr(), "/webhook/radarr")
    t += timedelta(seconds=2)
    sc.add("dl-queued-1", t, "sabnzbd", "script",
           sab_script("queue_added", r1["download_id"], r1["title"], "movies", r1["size"], t), hdr_script(), "/script/sabnzbd")
    t += timedelta(minutes=23, seconds=17)
    sc.add("dl-failed-1", t, "sabnzbd", "script",
           sab_script("post_processed", r1["download_id"], r1["title"], "movies", r1["size"], t, failed=True),
           hdr_script(), "/script/sabnzbd", note="SAB: 'Aborted, cannot be completed' (missing articles).")
    t += timedelta(minutes=1, seconds=7)
    queue = {
        "page": 1, "pageSize": 20, "sortKey": "timeleft", "sortDirection": "ascending", "totalRecords": 1,
        "records": [{
            "movieId": MICKEY["id"], "languages": [{"id": 1, "name": "English"}],
            "quality": {"quality": {"id": 3, "name": "WEBDL-1080p", "source": "webdl", "resolution": 1080, "modifier": "none"},
                        "revision": {"version": 1, "real": 0, "isRepack": False}},
            "customFormats": [], "customFormatScore": 1500, "size": r1["size"], "title": r1["title"],
            "sizeleft": 0, "timeleft": "00:00:00", "added": ts(t - timedelta(minutes=24, seconds=24)),
            "status": "failed", "trackedDownloadStatus": "warning", "trackedDownloadState": "importBlocked",
            "statusMessages": [{"title": r1["title"], "messages": ["Aborted, cannot be completed - https://sabnzbd.org/not-complete"]}],
            "errorMessage": "Aborted, cannot be completed - https://sabnzbd.org/not-complete",
            "downloadId": r1["download_id"], "protocol": "usenet", "downloadClient": "SABnzbd",
            "downloadClientHasPostImportCategory": False, "indexer": r1["indexer"],
            "outputPath": f"/downloads/incomplete/{r1['title']}", "id": 1846305211,
        }],
    }
    sc.add("queue-poll", t, "radarr", "poll", queue, {}, "GET /api/v3/queue?page=1&pageSize=20&includeMovie=false",
           note="Response body of a Radarr queue poll (what internal/poller/queue.go reads). It surfaces the failure "
                "reason, which no webhook carries. Radarr then blocklists the release. No suitable release turns up until day 3.")
    t = datetime(2026, 11, 17, 21, 47, 30, tzinfo=timezone.utc)
    sc.add("grab-2", t, "radarr", "webhook", radarr_grab(MICKEY, r2, SAB), hdr_radarr(), "/webhook/radarr",
           note="An RSS sync finds a new release about 2.5 days after the failure. Same movie, same attempt (no import happened in between).")
    t += timedelta(seconds=2)
    sc.add("dl-queued-2", t, "sabnzbd", "script",
           sab_script("queue_added", r2["download_id"], r2["title"], "movies", r2["size"], t), hdr_script(), "/script/sabnzbd")
    t += timedelta(minutes=31, seconds=55)
    sc.add("dl-done-2", t, "sabnzbd", "script",
           sab_script("post_processed", r2["download_id"], r2["title"], "movies", r2["size"], t), hdr_script(), "/script/sabnzbd")
    t += timedelta(minutes=1, seconds=31)
    file = {"id": 3399, "rel": "Mickey 17 (2025) {imdb-tt12299608} [WEBDL-1080p][EAC3 Atmos 5.1][h264]-FLUX.mkv",
            "size": 8583120118, "dateAdded": ts(t), "mi": {"h": 804, "w": 1920, "vcodec": "h264"}}
    sc.add("import", t, "radarr", "webhook", radarr_download(MICKEY, r2, SAB, file), hdr_radarr(), "/webhook/radarr")
    t = datetime(2026, 11, 18, 3, 0, 14, tzinfo=timezone.utc)
    sc.add("req-available", t, "overseerr", "webhook", overseerr("MEDIA_AVAILABLE", MICKEY, req, "AVAILABLE"),
           hdr_overseerr(), "/webhook/overseerr", note="The nightly media-server scan picks the file up. The flow took about 3 d 21 h in total.")
    exp = {
        "traces": [{
            "id": "T1", "notes": "a single logical workflow spanning ~93 h (the long-span strategy decides the physical shape)",
            "spans": [
                span("request", "media.request", "SERVER", None, "req-pending", "req-available", "OK",
                     attrs={"media.type": "movie", "media.tmdb_id": 696506, "media.attempt": 1}, keys=ROOT_KEYS + REQ_KEYS,
                     events=[{"name": "request.approved", "at_event": "req-approved"}]),
                span("grab-1", "radarr.grab", "CLIENT", "request", "grab-1", "dl-failed-1", "ERROR",
                     error_type="download.failed", attrs={"media.download_client_id": r1["download_id"]}, keys=GRAB_KEYS,
                     notes="It can end at dl-failed-1 (download.failed) or at grab-2 (arr.grab_superseded). Either way the status is ERROR.",
                     events=[{"name": "queue.issue", "at_event": "queue-poll",
                              "attrs": {"queue.status": "failed", "queue.tracked_state": "importBlocked"}}]),
                span("download-1", "download.transfer", "CLIENT", "request", "dl-queued-1", "dl-failed-1", "ERROR",
                     error_type="download.failed", parent_alternatives=["grab-1"], keys=DL_KEYS),
                span("grab-2", "radarr.grab", "CLIENT", "request", "grab-2", "import", "OK",
                     attrs={"media.download_client_id": r2["download_id"]}, keys=GRAB_KEYS),
                span("download-2", "download.transfer", "CLIENT", "request", "dl-queued-2", "dl-done-2", "OK",
                     parent_alternatives=["grab-2"], keys=DL_KEYS),
                span("import", "radarr.import", "INTERNAL", "request", "dl-done-2", "import", "OK",
                     parent_alternatives=["grab-2"], keys=IMPORT_KEYS),
            ]}],
        "links": [],
        "dropped_events": [],
        "invariants": [
            "The two grabs are siblings in the same attempt (media.attempt=1). The failure is not a new attempt or trace, unless your strategy segments by phase, in which case link the segments.",
            "The root's start is req-pending (day 0) and its end is req-available (day 4). Record the duration each backend reports.",
            "Whatever the long-span strategy, one query from the root trace ID must reach every span, either directly or by following links.",
            "The queue-poll failure reason appears on grab-1 or download-1 as a span event or an attribute.",
        ],
        "allowed_variations": [
            "Segmented traces, one per phase or per day, linked to a root or anchor span. State the segmentation rule.",
            "A root placeholder or 'heartbeat' emitted early, with the final root emitted at the end.",
            "grab-1 can end with arr.grab_superseded at grab-2 instead of download.failed at dl-failed-1.",
        ],
    }
    sc.write(exp, """
The long-trace test for backends. The events cover about 3 days 21 hours.
- The request waits a day for approval.
- The first download fails. A Radarr queue **poll** (kind `poll`) shows the failure reason, which no webhook carries.
- A second release is grabbed 2.5 days later and succeeds.
- Overseerr marks the request AVAILABLE in the nightly scan.

Use this fixture to check how Tempo and Jaeger handle a trace whose spans are emitted days apart, or
are emitted retroactively with old timestamps. See `backends/QUERY.md` for the Tempo search caveat.
""")


# ---------------------------------------------------------------------------
# (g) github-pr-to-deploy
# ---------------------------------------------------------------------------

REPO = {
    "id": 811223344, "node_id": "R_kgDOMFxyAA", "name": "widgets", "full_name": "acme-fixture/widgets",
    "private": False,
    "owner": {"login": "acme-fixture", "id": 170001, "node_id": "O_kgDOAAKYcQ", "type": "Organization",
              "html_url": "https://github.com/acme-fixture"},
    "html_url": "https://github.com/acme-fixture/widgets", "url": "https://api.github.com/repos/acme-fixture/widgets",
    "default_branch": "main", "visibility": "public",
}
ORG = {"login": "acme-fixture", "id": 170001, "node_id": "O_kgDOAAKYcQ",
       "url": "https://api.github.com/orgs/acme-fixture"}
DEV = {"login": "erin-dev", "id": 5550101, "node_id": "U_kgDOAFSy5Q", "type": "User",
       "html_url": "https://github.com/erin-dev"}
MAINT = {"login": "frank-maint", "id": 5550102, "node_id": "U_kgDOAFSy5g", "type": "User",
         "html_url": "https://github.com/frank-maint"}
BOT = {"login": "github-actions[bot]", "id": 41898282, "node_id": "MDM6Qm90NDE4OTgyODI=", "type": "Bot",
       "html_url": "https://github.com/apps/github-actions"}
HOOK_ID = "512345678"
HEAD_SHA = "9c1e4b7d2a6f8e0c3b5d7f9a1c2e4b6d8f0a2c4e"
BASE_SHA = "1f3a5c7e9b0d2f4a6c8e0b2d4f6a8c0e2b4d6f8a"
MERGE_SHA = "4e6a8c0f2b4d6e8a0c2f4b6d8e0a2c4f6b8d0e2a"


def gh_headers(event, delivery, body):
    raw = wire(body)
    return {
        "Content-Type": "application/json",
        "User-Agent": "GitHub-Hookshot/7c1a3f9",
        "X-GitHub-Event": event,
        "X-GitHub-Delivery": delivery,
        "X-GitHub-Hook-ID": HOOK_ID,
        "X-GitHub-Hook-Installation-Target-ID": str(REPO["id"]),
        "X-GitHub-Hook-Installation-Target-Type": "repository",
        "X-Hub-Signature": "sha1=" + hmac.new(GITHUB_SECRET.encode(), raw, hashlib.sha1).hexdigest(),
        "X-Hub-Signature-256": "sha256=" + hmac.new(GITHUB_SECRET.encode(), raw, hashlib.sha256).hexdigest(),
    }


def pr_obj(state, merged, t_created, t_updated, t_closed=None, merged_by=None):
    return {
        "url": "https://api.github.com/repos/acme-fixture/widgets/pulls/42",
        "id": 2190044221, "node_id": "PR_kwDOMFxyAM6CiYk9",
        "html_url": "https://github.com/acme-fixture/widgets/pull/42",
        "number": 42, "state": state, "locked": False,
        "title": "Add retry with backoff to webhook client",
        "user": DEV, "body": "Retries 5xx and connection resets with exponential backoff (max 5).",
        "created_at": ts(t_created), "updated_at": ts(t_updated),
        "closed_at": ts(t_closed) if t_closed else None, "merged_at": ts(t_closed) if merged else None,
        "merge_commit_sha": MERGE_SHA if merged else "b2d4f6a8c0e2a4c6e8a0c2e4a6c8e0a2c4e6a8c0",
        "assignee": None, "requested_reviewers": [], "labels": [], "draft": False,
        "head": {"label": "acme-fixture:feature/webhook-retry", "ref": "feature/webhook-retry", "sha": HEAD_SHA,
                 "user": ORG | {"type": "Organization"}, "repo": REPO},
        "base": {"label": "acme-fixture:main", "ref": "main", "sha": BASE_SHA,
                 "user": ORG | {"type": "Organization"}, "repo": REPO},
        "author_association": "MEMBER", "merged": merged, "mergeable": None, "rebaseable": None,
        "mergeable_state": "unknown", "merged_by": merged_by, "comments": 0, "review_comments": 0,
        "commits": 3, "additions": 148, "deletions": 21, "changed_files": 4,
    }


def workflow_run(run_id, name, path, event, status, conclusion, head_branch, head_sha, t_created, t_updated,
                 run_started, pr_numbers, workflow_id, run_number, actor):
    return {
        "id": run_id, "name": name, "node_id": f"WFR_kwLOMFxyAM8AAAAC{run_id % 100000000:08d}",
        "head_branch": head_branch, "head_sha": head_sha, "path": path,
        "display_title": "Add retry with backoff to webhook client", "run_number": run_number,
        "event": event, "status": status, "conclusion": conclusion, "workflow_id": workflow_id,
        "check_suite_id": run_id // 1000 + 7, "url": f"https://api.github.com/repos/acme-fixture/widgets/actions/runs/{run_id}",
        "html_url": f"https://github.com/acme-fixture/widgets/actions/runs/{run_id}",
        "pull_requests": [{"url": f"https://api.github.com/repos/acme-fixture/widgets/pulls/{n}", "id": 2190044221,
                           "number": n, "head": {"ref": "feature/webhook-retry", "sha": HEAD_SHA, "repo": {"id": REPO["id"], "name": "widgets"}},
                           "base": {"ref": "main", "sha": BASE_SHA, "repo": {"id": REPO["id"], "name": "widgets"}}}
                          for n in pr_numbers],
        "created_at": ts(t_created), "updated_at": ts(t_updated), "actor": actor, "triggering_actor": actor,
        "run_attempt": 1, "run_started_at": ts(run_started),
        "head_commit": {"id": head_sha, "tree_id": "aa" + head_sha[2:], "message": "Add retry with backoff to webhook client",
                        "timestamp": ts(t_created - timedelta(minutes=2)),
                        "author": {"name": "Erin Dev", "email": "erin@example.com"},
                        "committer": {"name": "GitHub", "email": "noreply@github.com"}},
        "repository": REPO, "head_repository": REPO,
    }


def gen_g():
    sc = Scenario("github-pr-to-deploy", "g",
                  "GitHub PR opened -> CI workflow_run/check_suite -> merged -> deploy workflow -> deployment_status success")
    t0 = datetime(2026, 11, 20, 14, 2, 17, tzinfo=timezone.utc)
    ci_wf, dep_wf = 98765401, 98765402
    ci_run, dep_run = 11234567801, 11234598702
    deliveries = iter([
        "6e0b9c20-c6a1-11f1-8a3c-0f6b1d2e3a40", "7a2d4e60-c6a1-11f1-9b1e-5c3a2f1e0d71",
        "7d9f1a80-c6a1-11f1-8d0e-3b2a1c0f9e82", "b13e5c00-c6a2-11f1-8e7f-1a2b3c4d5e93",
        "b2c4d6e0-c6a2-11f1-9a1b-2c3d4e5f6a04", "e6f80a10-c6a5-11f1-8c2d-3e4f5a6b7c15",
        "e8a1c2e0-c6a5-11f1-9e3f-4a5b6c7d8e26", "f1b3d5f0-c6a5-11f1-8f40-5b6c7d8e9f37",
        "f3c5e710-c6a5-11f1-9051-6c7d8e9f0a48", "2a4c6e80-c6a6-11f1-8162-7d8e9f0a1b59",
        "2c5e7090-c6a6-11f1-9273-8e9f0a1b2c60", "0d1e2f30-c6a1-11f1-8000-000000000001",
    ])

    def add(id_, at, event, body, note=None):
        sc.add(id_, at, "github", "webhook", body, gh_headers(event, next(deliveries), body), "/webhook/github", note)

    ping_at = t0 - timedelta(days=1, hours=3)
    add("ping", ping_at, "ping", {
        "zen": "Design for failure.", "hook_id": int(HOOK_ID),
        "hook": {"type": "Repository", "id": int(HOOK_ID), "name": "web", "active": True,
                 "events": ["pull_request", "workflow_run", "check_suite", "deployment", "deployment_status"],
                 "config": {"content_type": "json", "insecure_ssl": "0", "url": "https://tracearr.example.net/webhook/github"},
                 "created_at": ts(ping_at), "updated_at": ts(ping_at)},
        "repository": REPO, "sender": MAINT}, note="Sent when the hook is created. Drop it.")
    add("pr-opened", t0, "pull_request", {"action": "opened", "number": 42, "pull_request": pr_obj("open", False, t0, t0),
                                          "repository": REPO, "organization": ORG, "sender": DEV},
        note="Payload trimmed to the fields a correlator plausibly uses. The real payload has many more *_url fields.")
    t1 = t0 + timedelta(seconds=4)
    add("ci-requested", t1, "workflow_run", {
        "action": "requested",
        "workflow_run": workflow_run(ci_run, "CI", ".github/workflows/ci.yml", "pull_request", "queued", None,
                                     "feature/webhook-retry", HEAD_SHA, t1, t1, t1, [42], ci_wf, 1287, DEV),
        "workflow": {"id": ci_wf, "name": "CI", "path": ".github/workflows/ci.yml", "state": "active"},
        "repository": REPO, "organization": ORG, "sender": DEV})
    t2 = t1 + timedelta(seconds=9)
    add("ci-in-progress", t2, "workflow_run", {
        "action": "in_progress",
        "workflow_run": workflow_run(ci_run, "CI", ".github/workflows/ci.yml", "pull_request", "in_progress", None,
                                     "feature/webhook-retry", HEAD_SHA, t1, t2, t2, [42], ci_wf, 1287, DEV),
        "workflow": {"id": ci_wf, "name": "CI", "path": ".github/workflows/ci.yml", "state": "active"},
        "repository": REPO, "organization": ORG, "sender": DEV})
    t3 = t2 + timedelta(minutes=6, seconds=31)
    add("checksuite-completed", t3, "check_suite", {
        "action": "completed",
        "check_suite": {"id": ci_run // 1000 + 7, "node_id": "CS_kwDOMFxyAM8AAAAG1a2b3c", "head_branch": "feature/webhook-retry",
                        "head_sha": HEAD_SHA, "status": "completed", "conclusion": "success",
                        "url": f"https://api.github.com/repos/acme-fixture/widgets/check-suites/{ci_run // 1000 + 7}",
                        "before": BASE_SHA, "after": HEAD_SHA,
                        "pull_requests": [{"number": 42, "head": {"ref": "feature/webhook-retry", "sha": HEAD_SHA},
                                           "base": {"ref": "main", "sha": BASE_SHA}}],
                        "app": {"id": 15368, "slug": "github-actions", "name": "GitHub Actions"},
                        "created_at": ts(t1), "updated_at": ts(t3), "rerequestable": True, "runs_rerequestable": False,
                        "latest_check_runs_count": 3, "head_commit": {"id": HEAD_SHA, "message": "Add retry with backoff to webhook client"}},
        "repository": REPO, "organization": ORG, "sender": BOT},
        note="Delivered just BEFORE workflow_run.completed for the same run (a real-world race). The check suite ID ties it to the run.")
    t4 = t3 + timedelta(seconds=1)
    add("ci-completed", t4, "workflow_run", {
        "action": "completed",
        "workflow_run": workflow_run(ci_run, "CI", ".github/workflows/ci.yml", "pull_request", "completed", "success",
                                     "feature/webhook-retry", HEAD_SHA, t1, t4, t2, [42], ci_wf, 1287, DEV),
        "workflow": {"id": ci_wf, "name": "CI", "path": ".github/workflows/ci.yml", "state": "active"},
        "repository": REPO, "organization": ORG, "sender": DEV})
    t5 = t4 + timedelta(minutes=47, seconds=12)
    add("pr-merged", t5, "pull_request", {"action": "closed", "number": 42,
                                          "pull_request": pr_obj("closed", True, t0, t5, t5, MAINT),
                                          "repository": REPO, "organization": ORG, "sender": MAINT},
        note="action=closed with merged=true. merge_commit_sha is the key to the deploy.")
    t6 = t5 + timedelta(seconds=3)

    def dep_run_body(action, status, conclusion, t_upd, started):
        wr = workflow_run(dep_run, "Deploy", ".github/workflows/deploy.yml", "push", status, conclusion,
                          "main", MERGE_SHA, t6, t_upd, started, [], dep_wf, 512, MAINT)
        wr["display_title"] = "Merge pull request #42 from acme-fixture/feature/webhook-retry"
        wr["head_commit"]["message"] = "Merge pull request #42 from acme-fixture/feature/webhook-retry\n\nAdd retry with backoff to webhook client"
        return {"action": action, "workflow_run": wr,
                "workflow": {"id": dep_wf, "name": "Deploy", "path": ".github/workflows/deploy.yml", "state": "active"},
                "repository": REPO, "organization": ORG, "sender": MAINT}

    add("deploy-requested", t6, "workflow_run", dep_run_body("requested", "queued", None, t6, t6),
        note="A push to main triggers the Deploy workflow. pull_requests is empty, so it links back to the PR only through head_sha == merge_commit_sha.")
    t7 = t6 + timedelta(minutes=2, seconds=5)
    deployment = {
        "url": "https://api.github.com/repos/acme-fixture/widgets/deployments/2231998877", "id": 2231998877,
        "node_id": "DE_kwDOMFxyAM6FCX2d", "task": "deploy", "original_environment": "production",
        "environment": "production", "description": None, "created_at": ts(t7), "updated_at": ts(t7),
        "statuses_url": "https://api.github.com/repos/acme-fixture/widgets/deployments/2231998877/statuses",
        "repository_url": "https://api.github.com/repos/acme-fixture/widgets", "creator": BOT, "sha": MERGE_SHA,
        "ref": "main", "payload": {}, "transient_environment": False, "production_environment": True,
        "performed_via_github_app": {"id": 15368, "slug": "github-actions", "name": "GitHub Actions"},
    }
    add("deployment-created", t7, "deployment", {
        "action": "created", "deployment": deployment,
        "workflow": {"id": dep_wf, "name": "Deploy", "path": ".github/workflows/deploy.yml"},
        "workflow_run": {"id": dep_run, "name": "Deploy", "head_sha": MERGE_SHA, "run_attempt": 1, "status": "in_progress"},
        "repository": REPO, "organization": ORG, "sender": BOT},
        note="The deploy job's `environment: production` creates the deployment.")
    t8 = t7 + timedelta(seconds=2)

    def dstatus(state, at, sid):
        return {"action": "created",
                "deployment_status": {"url": f"https://api.github.com/repos/acme-fixture/widgets/deployments/2231998877/statuses/{sid}",
                                      "id": sid, "node_id": f"DES_kwDOMFxyAM{sid}", "state": state, "creator": BOT,
                                      "description": "", "environment": "production",
                                      "target_url": f"https://github.com/acme-fixture/widgets/actions/runs/{dep_run}/job/31234567890",
                                      "created_at": ts(at), "updated_at": ts(at),
                                      "deployment_url": deployment["url"], "repository_url": deployment["repository_url"],
                                      "environment_url": "https://widgets.example.com" if state == "success" else ""},
                "deployment": deployment | {"updated_at": ts(at)},
                "workflow": {"id": dep_wf, "name": "Deploy", "path": ".github/workflows/deploy.yml"},
                "workflow_run": {"id": dep_run, "name": "Deploy", "head_sha": MERGE_SHA, "run_attempt": 1, "status": "in_progress"},
                "repository": REPO, "organization": ORG, "sender": BOT}

    add("deploy-status-in-progress", t8, "deployment_status", dstatus("in_progress", t8, 7001122301))
    t9 = t8 + timedelta(minutes=3, seconds=48)
    add("deploy-status-success", t9, "deployment_status", dstatus("success", t9, 7001122302))
    t10 = t9 + timedelta(seconds=6)
    add("deploy-completed", t10, "workflow_run", dep_run_body("completed", "completed", "success", t10, t6 + timedelta(seconds=4)))

    vcs = {"vcs.repository.url.full": "https://github.com/acme-fixture/widgets", "vcs.change.id": "42"}
    exp = {
        "traces": [
            {"id": "T1", "notes": "PR lifecycle (keyed by repo + PR number)",
             "spans": [
                 span("pr", "pull_request #42", "SERVER", None, "pr-opened", "pr-merged", "OK",
                      attrs=vcs | {"vcs.change.state": "merged", "vcs.ref.head.name": "feature/webhook-retry",
                                   "vcs.ref.head.revision": HEAD_SHA, "vcs.ref.base.name": "main"},
                      keys=["vcs.change.title", "vcs.provider.name"]),
                 span("ci", "CI", "INTERNAL", "pr", "ci-requested", "ci-completed", "OK",
                      attrs={"cicd.pipeline.name": "CI", "cicd.pipeline.run.id": str(ci_run),
                             "cicd.pipeline.result": "success", "vcs.ref.head.revision": HEAD_SHA},
                      keys=["cicd.pipeline.run.url.full"],
                      events=[{"name": "run.in_progress", "at_event": "ci-in-progress"},
                              {"name": "check_suite.completed", "at_event": "checksuite-completed"}]),
             ]},
            {"id": "T2", "notes": "deploy pipeline run (keyed by merge commit SHA / run id)",
             "spans": [
                 span("deploy-run", "Deploy", "SERVER", None, "deploy-requested", "deploy-completed", "OK",
                      attrs={"cicd.pipeline.name": "Deploy", "cicd.pipeline.run.id": str(dep_run),
                             "cicd.pipeline.result": "success", "vcs.ref.head.revision": MERGE_SHA}),
                 span("deployment", "deploy production", "INTERNAL", "deploy-run", "deployment-created", "deploy-status-success", "OK",
                      attrs={"deployment.environment.name": "production", "deployment.id": "2231998877",
                             "deployment.status": "succeeded"},
                      events=[{"name": "deployment_status.in_progress", "at_event": "deploy-status-in-progress"}]),
             ]},
        ],
        "links": [{"from": "T2.deploy-run", "to": "T1.pr", "attrs": {"vcs.ref.head.revision": MERGE_SHA},
                   "notes": "joined through pull_request.merge_commit_sha == workflow_run.head_sha / deployment.sha"}],
        "dropped_events": ["ping"],
        "invariants": [
            "Every X-Hub-Signature-256 verifies with the secret 'tracearr-fixture-secret' over the wire bytes. Reject the event if the signature doesn't verify.",
            "X-GitHub-Delivery is unique per event and is the natural dedup key.",
            "check_suite.completed, delivered before workflow_run.completed, still lands on the CI span.",
            "The deploy run is correlated to the PR purely by SHA. It must not need the PR number, which the push-triggered run doesn't carry.",
            "None of the media.* vocabulary is needed. The definition for this source uses generic keys only.",
        ],
        "allowed_variations": [
            "A single trace, with the deploy run as a child of the PR root and the root extended to deploy-completed. This is acceptable if the generic model can't express links, but say so.",
            "The CI and deploy spans can use CICD semconv names (`cicd.pipeline.run` / task spans) instead of the workflow name.",
        ],
    }
    sc.write(exp, """
A non-media flow, to prove the model is generic. GitHub repository webhooks cover the following:
- A PR opens and CI runs (`workflow_run` requested, then in_progress, then completed, with a
  `check_suite` completed racing it).
- The PR is merged.
- The push to main runs a Deploy workflow, which creates a `deployment` and posts `deployment_status`
  in_progress and then success.

The correlation keys are the PR number and head SHA (PR ↔ CI), and the merge commit SHA, which
equals the deploy run's head_sha and deployment.sha (PR ↔ deploy).

Headers are the real GitHub set: X-GitHub-Event, X-GitHub-Delivery, X-GitHub-Hook-ID,
X-Hub-Signature (sha1) and X-Hub-Signature-256. They are signed with the documented test secret
`tracearr-fixture-secret` over the wire bytes, which are the compact JSON form of `body`; see
fixtures/README.md. The payloads are trimmed to plausible fields, but their structure and key names
are GitHub's.
""")


# ---------------------------------------------------------------------------
# (h) network-arr-grab
# ---------------------------------------------------------------------------

ANDOR = {"tvdbId": 393189, "tmdbId": 83867, "imdbId": "tt9253284", "title": "Andor", "year": 2022}


def net(sc, id_, at, src, dst, method, url, req_headers, req_body, status, resp_headers, resp_body, dur_ms, note=None):
    body = {
        "conn": {"src_app": src[0], "src": src[1], "dst_app": dst[0], "dst": dst[1], "tls": False},
        "request": {"method": method, "url": url, "proto": "HTTP/1.1", "headers": req_headers, "body": req_body},
        "response": {"status": status, "headers": resp_headers, "body": resp_body,
                     "at": ts(at + timedelta(milliseconds=dur_ms))},
        "duration_ms": dur_ms,
    }
    sc.add(id_, at, "net-tap", "network", body, {}, None, note)


def gen_h():
    sc = Scenario("network-arr-grab", "h",
                  "Raw HTTP pairs seen by a reverse-proxy tap: Overseerr->Sonarr add series, Sonarr->SABnzbd addfile/queue/history")
    OV = ("overseerr", "172.20.0.10:41872")
    SO = ("sonarr", "172.20.0.11:8989")
    SO_C = ("sonarr", "172.20.0.11:50322")
    SA = ("sabnzbd", "172.20.0.7:8080")
    PR_C = ("prowlarr", "172.20.0.12:39114")
    json_h = {"Content-Type": "application/json; charset=utf-8"}
    ov_h = {"Accept": "application/json, text/plain, */*", "X-Api-Key": SONARR_APIKEY,
            "User-Agent": "axios/1.7.7", "Host": "sonarr:8989", "Connection": "keep-alive"}
    so_h = {"User-Agent": "Sonarr/4.0.11.2680 (alpine 3.20.3)", "Accept": "application/json", "Host": "sabnzbd:8080",
            "Accept-Encoding": "gzip, deflate, br"}
    nzo = "SABnzbd_nzo_k2m4p6r8"
    rel = "Andor.S02.1080p.DSNP.WEB-DL.DDP5.1.Atmos.H.264-FLUX"
    t = datetime(2026, 11, 22, 19, 40, 2, tzinfo=timezone.utc)

    lookup_series = {
        "title": "Andor", "sortTitle": "andor", "status": "ended", "ended": True,
        "overview": "The tale of the burgeoning rebellion against the Empire.", "network": "Disney+",
        "images": [], "originalLanguage": {"id": 1, "name": "English"},
        "seasons": [{"seasonNumber": 1, "monitored": False}, {"seasonNumber": 2, "monitored": False}],
        "year": 2022, "path": "", "qualityProfileId": 0, "seasonFolder": False, "monitored": False,
        "monitorNewItems": "all", "useSceneNumbering": False, "runtime": 45, "tvdbId": 393189,
        "tvRageId": 0, "tvMazeId": 50771, "tmdbId": 83867, "firstAired": "2022-09-21T00:00:00Z",
        "seriesType": "standard", "cleanTitle": "andor", "imdbId": "tt9253284", "titleSlug": "andor",
        "folder": "Andor", "genres": ["Action", "Adventure", "Drama", "Science Fiction"], "tags": [],
        "added": "0001-01-01T00:00:00Z", "ratings": {"votes": 0, "value": 0}, "languageProfileId": 1,
    }
    net(sc, "ov-lookup", t, OV, SO, "GET", "/api/v3/series/lookup?term=tvdb:393189", ov_h, "",
        200, json_h, json.dumps([lookup_series], separators=(",", ":")), 412,
        note="Overseerr approves request 106 (Andor S2) and asks Sonarr about the series.")
    t += timedelta(milliseconds=640)
    add_req = {"tvdbId": 393189, "title": "Andor", "qualityProfileId": 6, "languageProfileId": 1,
               "seasons": [{"seasonNumber": 1, "monitored": False}, {"seasonNumber": 2, "monitored": True}],
               "tags": [], "seasonFolder": True, "monitored": True, "rootFolderPath": "/tv",
               "seriesType": "standard", "addOptions": {"ignoreEpisodesWithFiles": True, "searchForMissingEpisodes": True}}
    added = dict(lookup_series, id=27, path="/tv/Andor (2022)", qualityProfileId=6, seasonFolder=True, monitored=True,
                 seasons=add_req["seasons"], added=ts(t + timedelta(milliseconds=180)), rootFolderPath="/tv")
    net(sc, "ov-add-series", t, OV, SO, "POST", "/api/v3/series", ov_h | {"Content-Type": "application/json"},
        json.dumps(add_req, separators=(",", ":")), 201, json_h | {"Location": "http://sonarr:8989/api/v3/series/27"},
        json.dumps(added, separators=(",", ":")), 233,
        note="The response assigns Sonarr series id 27. That is the only place the tvdbId -> seriesId binding appears on the wire.")
    t += timedelta(seconds=28)
    q_empty = {"queue": {"version": "4.4.1", "paused": False, "status": "Idle", "speedlimit": "100", "speed": "0  ",
                         "kbpersec": "0.00", "noofslots": 0, "noofslots_total": 0, "start": 0, "limit": 0, "slots": []}}
    net(sc, "sab-queue-poll-idle", t, SO_C, SA, "GET",
        f"/api?mode=queue&apikey={SAB_APIKEY}&output=json&start=0&limit=0", so_h, "",
        200, json_h, json.dumps(q_empty, separators=(",", ":")), 9,
        note="Background noise: Sonarr polls SAB's queue about every 60 s. Drop it, or use it only as progress.")
    t += timedelta(seconds=19, milliseconds=410)
    boundary = "----------------------------8dd0a3c5e9f1b27"
    nzb = ('<?xml version="1.0" encoding="UTF-8"?>\n'
           '<!DOCTYPE nzb PUBLIC "-//newzBin//DTD NZB 1.1//EN" "http://www.newzbin.com/DTD/nzb/nzb-1.1.dtd">\n'
           '<nzb xmlns="http://www.newzbin.com/DTD/2003/nzb">\n'
           ' <head><meta type="name">' + rel + '</meta></head>\n'
           ' <file poster="FLUX &lt;flux@example.invalid&gt;" date="1763830000" subject="[01/94] - &quot;' + rel + '.part01.rar&quot; yEnc (1/2087)">\n'
           '  <groups><group>alt.binaries.example</group></groups>\n'
           '  <segments><segment bytes="739821" number="1">fixture-part1of2087@example.invalid</segment></segments>\n'
           ' </file>\n'
           ' <!-- truncated: 93 more files -->\n'
           '</nzb>\n')
    mp = (f"--{boundary}\r\n"
          f'Content-Disposition: form-data; name="name"; filename="{rel}.nzb"\r\n'
          f"Content-Type: application/x-nzb\r\n\r\n{nzb}\r\n--{boundary}--\r\n")
    net(sc, "sab-addfile", t, SO_C, SA, "POST",
        f"/api?mode=addfile&apikey={SAB_APIKEY}&output=json&cat=tv&priority=-100",
        so_h | {"Content-Type": f"multipart/form-data; boundary={boundary}"}, mp,
        200, json_h, json.dumps({"status": True, "nzo_ids": [nzo]}, separators=(",", ":")), 187,
        note="The grab. The API key is in the QUERY STRING and must be redacted from every exported attribute. "
             "The release name comes from the multipart filename. The download id comes only from the RESPONSE (nzo_ids). "
             "Sonarr's SabnzbdProxy uses addfile (it fetches the NZB itself), and the URL parameter order follows its BuildRequest.")
    t += timedelta(seconds=2, milliseconds=50)
    net(sc, "sab-addurl-unrelated", t, PR_C, SA, "GET",
        f"/api?mode=addurl&name=https%3A%2F%2Fapi.nzbgeek.info%2Fapi%3Ft%3Dget%26id%3Dabc123%26apikey%3DREDACTED&nzbname=Some.Other.Release.2024.1080p.WEB-DL-GRP&cat=prowlarr&priority=-100&apikey={SAB_APIKEY}&output=json",
        {"User-Agent": "Prowlarr/1.27.0.4852 (alpine 3.20.3)", "Host": "sabnzbd:8080"}, "",
        200, json_h, json.dumps({"status": True, "nzo_ids": ["SABnzbd_nzo_z9y8x7w6"]}, separators=(",", ":")), 344,
        note="An UNRELATED manual grab from Prowlarr's UI, using the addurl form of the SAB API. It must not join the Andor trace. "
             "Which *arr uses addurl vs addfile varies by app and version; the shape follows the SAB API docs.")
    t += timedelta(minutes=6, seconds=1)
    q = {"queue": {"version": "4.4.1", "paused": False, "status": "Downloading", "speedlimit": "100",
                   "speed": "61.2 M", "kbpersec": "62668.80", "noofslots": 1, "noofslots_total": 1, "start": 0, "limit": 0,
                   "slots": [{"status": "Downloading", "index": 0, "password": "", "avg_age": "3d", "script": "None",
                              "has_rating": False, "mb": "33182.41", "mbleft": "20905.02", "mbmissing": "0.0",
                              "size": "32.4 GB", "sizeleft": "20.4 GB", "filename": rel, "labels": [], "priority": "Normal",
                              "cat": "tv", "timeleft": "0:05:41", "percentage": "37", "nzo_id": nzo, "unpackopts": "3"}]}}
    net(sc, "sab-queue-poll", t, SO_C, SA, "GET", f"/api?mode=queue&apikey={SAB_APIKEY}&output=json&start=0&limit=0",
        so_h, "", 200, json_h, json.dumps(q, separators=(",", ":")), 11,
        note="Progress (37%). This can become a span event or attribute on the download span.")
    t += timedelta(seconds=12)
    sq = [{"seriesId": 27, "episodeId": 51000 + i, "seasonNumber": 2, "title": rel, "status": "downloading",
           "trackedDownloadStatus": "ok", "trackedDownloadState": "downloading", "statusMessages": [],
           "downloadId": nzo, "protocol": "usenet", "downloadClient": "SABnzbd", "size": 34794170777, "sizeleft": 21920718479,
           "timeleft": "00:05:41", "indexer": "DrunkenSlug (Prowlarr)", "episodeHasFile": False, "id": 1903882211 + i}
          for i in range(2)]
    net(sc, "ov-sonarr-queue", t, ("overseerr", "172.20.0.10:41880"), SO, "GET",
        "/api/v3/queue?includeEpisode=true&page=1&pageSize=100", ov_h, "", 200, json_h,
        json.dumps({"page": 1, "pageSize": 100, "sortKey": "timeleft", "sortDirection": "ascending",
                    "totalRecords": 2, "records": sq}, separators=(",", ":")), 58,
        note="Overseerr's download-sync job polls Sonarr. The response binds seriesId 27 to downloadId (nzo), the "
             "cross-app join visible on the wire. Records are truncated to 2 of the 12 episodes.")
    t += timedelta(minutes=6, seconds=33)
    hist = {"history": {"noofslots": 1, "ppslots": 0, "day_size": "32.4 G", "week_size": "32.4 G", "month_size": "32.4 G",
                        "total_size": "8.1 T", "last_history_update": int(t.timestamp()),
                        "slots": [{"id": 9182, "completed": int(t.timestamp()) - 4, "name": rel, "nzb_name": rel + ".nzb",
                                   "category": "tv", "pp": "D", "script": "None", "report": "", "url": "",
                                   "status": "Completed", "nzo_id": nzo, "storage": f"/downloads/complete/tv/{rel}",
                                   "path": f"/downloads/incomplete/{rel}", "script_log": "", "script_line": "",
                                   "download_time": 749, "postproc_time": 61, "stage_log": [], "downloaded": 34794170777,
                                   "completeness": None, "fail_message": "", "url_info": "", "bytes": 34794170777,
                                   "meta": None, "series": "", "md5sum": "", "password": "", "duplicate_key": "andor/2",
                                   "archive": False, "time_added": int(t.timestamp()) - 814, "size": "32.4 GB",
                                   "loaded": False, "retry": 0}]}}
    net(sc, "sab-history", t, SO_C, SA, "GET",
        f"/api?mode=history&apikey={SAB_APIKEY}&output=json&start=0&limit=60&category=tv", so_h, "",
        200, json_h, json.dumps(hist, separators=(",", ":")), 23,
        note="The download completed. The completion time is history.slots[].completed (unix), which predates this request.")
    exp = {
        "traces": [
            {"id": "T1", "notes": "inferred purely from network captures (no webhooks)",
             "spans": [
                 span("series-add", "sonarr.series.add", "SERVER", None, "ov-add-series", "ov-add-series", "OK",
                      attrs={"media.tvdb_id": 393189, "sonarr.series_id": 27, "http.request.method": "POST",
                             "http.response.status_code": 201, "server.address": "sonarr"},
                      notes="Or name it per HTTP semconv ('POST /api/v3/series'). The lookup call can be a sibling or be dropped."),
                 span("grab", "sonarr.grab", "CLIENT", "series-add", "sab-addfile", "sab-addfile", "OK",
                      attrs={"media.download_client_id": nzo, "media.release_title": rel, "media.category": "tv",
                             "media.protocol": "usenet"},
                      notes="Built from the request URL (mode=addfile, cat) + multipart filename + response nzo_ids."),
                 span("download", "download.transfer", "CLIENT", "series-add", "sab-addfile", "sab-history", "OK",
                      parent_alternatives=["grab"], attrs={"media.download_client_id": nzo},
                      events=[{"name": "download.progress", "at_event": "sab-queue-poll", "attrs": {"download.percent": 37}}],
                      notes="Ideally the end is history.completed (the time in the body), not the time the poll was captured."),
             ]},
            {"id": "T2", "notes": "the unrelated Prowlarr addurl grab (optional; may be dropped as noise)",
             "spans": [span("other-grab", "sabnzbd.addurl", "CLIENT", None, "sab-addurl-unrelated", "sab-addurl-unrelated",
                            "OK", attrs={"media.download_client_id": "SABnzbd_nzo_z9y8x7w6"}, optional=True)]},
        ],
        "links": [],
        "dropped_events": ["sab-queue-poll-idle"],
        "invariants": [
            f"The SAB API key ({SAB_APIKEY}) and the Sonarr API key ({SONARR_APIKEY}) do NOT appear in any exported span name, attribute, event or log.",
            "Series-add, grab and download join through these keys: tvdbId -> Sonarr seriesId (POST response) -> downloadId/nzo_id (Sonarr queue poll, or the addfile response in time order). They are never joined by matching titles.",
            "The unrelated addurl nzo_id does not join T1.",
            "Response bodies are needed for nzo_ids and series id. Record whether your capture method can see them (07-network-capture.md: open question for eBPF).",
        ],
        "allowed_variations": [
            "Joining grab to series-add can use time proximity plus the Sonarr queue poll ('ov-sonarr-queue'). State the rule used and its failure modes.",
            "The output may be events in the contract format (fixtures/contract.go) and not spans, if the prototype is the capture half only.",
        ],
        "secrets_must_not_leak": [SAB_APIKEY, SONARR_APIKEY],
    }
    sc.write(exp, """
For the network-capture spike (D7). There are no webhooks here. Each event is one HTTP request and
response pair, as a reverse-proxy tap or an eBPF probe would observe it. `body.request.body` and
`body.response.body` are the raw bytes as strings: a JSON text, a multipart text, or an empty string.
The `at` of an event is the request start, and `body.response.at` is the response end.

The flow is as follows:
1. Overseerr looks up and adds the series in Sonarr. The response carries Sonarr series id 27.
2. Sonarr sends the NZB to SAB with `mode=addfile`. The API key is in the query string, and the
   response carries `nzo_ids`.
3. SAB queue and history polls show progress and completion.
4. Overseerr's queue sync binds seriesId to downloadId.

Noise: an idle queue poll, and an unrelated Prowlarr `addurl` grab.
""")


def main():
    for g in (gen_a, gen_b, gen_c, gen_d, gen_e, gen_f, gen_g, gen_h):
        g()
    print("wrote fixtures to", ROOT)


if __name__ == "__main__":
    main()
