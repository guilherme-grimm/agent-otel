#!/usr/bin/env python3
"""Publish the title and origin of recent agent sessions as an OTLP metric, for dashboards to join on session id.

agent_session_info{session_id, title, source} = time of this push, in unix seconds.

Reads T3 Code's, opencode's and Claude Code's local state read-only. Those formats are internal to each tool, so one that
is missing or has changed is reported and skipped.
"""

import json
import os
import pathlib
import sqlite3
import sys
import time
import urllib.request

DAYS = 14
TITLE_MAX = 200
HOME = pathlib.Path.home()
T3_DB = pathlib.Path(os.environ.get("T3CODE_HOME", HOME / ".t3")) / "userdata/statev2.sqlite"
OPENCODE_DB = pathlib.Path(os.environ.get("XDG_DATA_HOME", HOME / ".local/share")) / "opencode/opencode.db"
CLAUDE_DIR = pathlib.Path(os.environ.get("CLAUDE_CONFIG_DIR", HOME / ".claude")) / "projects"
CACHE = pathlib.Path(os.environ.get("XDG_CACHE_HOME", HOME / ".cache")) / "agent-otel/claude-titles.json"


def rows(path, sql, *args):
    db = sqlite3.connect(f"{path.resolve().as_uri()}?mode=ro", uri=True, timeout=5)
    try:
        return db.execute(sql, args).fetchall()
    finally:
        db.close()


def t3(path, since):
    """Every provider session of a T3 thread; the thread's title is the one the user sees."""
    found = rows(
        path,
        """select json_extract(p.payload_json, '$.nativeThreadRef.nativeId'), t.title
           from orchestration_v2_projection_provider_threads p
           join orchestration_v2_projection_threads t using (thread_id)
           where unixepoch(p.updated_at) >= ?""",
        since,
    )
    return {sid: (title or "", "t3") for sid, title in found if sid}


def opencode(path, since, labels):
    """labels maps a directory to the source its sessions get, for launchers that work in a known place."""
    found = rows(path, "select id, title, directory from session_v2 where time_updated >= ?", since * 1000)
    out = {}
    for sid, title, directory in found:
        inside = (name for root, name in labels.items() if pathlib.PurePath(directory or "/").is_relative_to(root))
        out[sid] = (title or "", next(inside, "cli"))
    return out


def claude_title(path):
    title = ""
    with open(path, encoding="utf-8", errors="replace") as lines:
        for line in lines:
            if '-title"' not in line[:200]:
                continue
            try:
                entry = json.loads(line)
            except ValueError:
                continue
            title = entry.get("customTitle") or entry.get("aiTitle") or title
    return title


def claude(root, since, cache_path):
    """Transcripts are large, so a title is only read again when its file has changed."""
    try:
        cache = json.loads(cache_path.read_text())
    except (OSError, ValueError):
        cache = {}
    fresh, out = {}, {}
    for path in root.glob("*/*.jsonl"):
        stat = path.stat()
        if stat.st_mtime < since:
            continue
        stamp = [stat.st_mtime_ns, stat.st_size]
        hit = cache.get(str(path))
        title = hit[1] if hit and hit[0] == stamp else claude_title(path)
        fresh[str(path)] = [stamp, title]
        out[path.stem] = (title, "cli")
    cache_path.parent.mkdir(parents=True, exist_ok=True)
    tmp = cache_path.with_suffix(".tmp")
    tmp.write_text(json.dumps(fresh))
    tmp.replace(cache_path)
    return out


def payload(sessions, now):
    def attr(key, value):
        return {"key": key, "value": {"stringValue": value}}

    points = [
        {
            "timeUnixNano": str(now * 10**9),
            "asInt": str(now),
            "attributes": [attr("session_id", sid), attr("title", title[:TITLE_MAX]), attr("source", source)],
        }
        for sid, (title, source) in sessions.items()
    ]
    metric = {"name": "agent_session_info", "gauge": {"dataPoints": points}}
    resource = {"attributes": [attr("service.name", "agent-otel-sessions")]}
    return {"resourceMetrics": [{"resource": resource, "scopeMetrics": [{"metrics": [metric]}]}]}


def collect(since, labels):
    sessions = {}
    # T3 comes last: its sessions are also in opencode's and Claude Code's own state.
    for name, path, read in (
        ("claude", CLAUDE_DIR, lambda p: claude(p, since, CACHE)),
        ("opencode", OPENCODE_DB, lambda p: opencode(p, since, labels)),
        ("t3", T3_DB, lambda p: t3(p, since)),
    ):
        if not path.exists():
            continue
        try:
            sessions.update(read(path))
        except (OSError, sqlite3.Error) as err:
            print(f"{name}: skipped: {err}", file=sys.stderr)
    return sessions


def main():
    labels = dict(reversed(arg.split("=", 1)) for arg in sys.argv[1:])
    now = int(time.time())
    sessions = collect(now - DAYS * 86400, labels)
    if not sessions:
        return
    endpoint = os.environ.get("OTEL_EXPORTER_OTLP_ENDPOINT", "http://localhost:4318").rstrip("/")
    request = urllib.request.Request(
        f"{endpoint}/v1/metrics",
        json.dumps(payload(sessions, now)).encode(),
        {"content-type": "application/json"},
    )
    urllib.request.urlopen(request, timeout=10).close()


if __name__ == "__main__":
    main()
