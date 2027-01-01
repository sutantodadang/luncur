"""Verify an actual snapshot and subsequent scale change on one SSE stream."""
import json
import subprocess
import time
import urllib.request


def events(response):
    event, data = "", []
    for raw in response:
        line = raw.decode().rstrip("\r\n")
        if not line:
            if event and data:
                yield event, json.loads("\n".join(data))
            event, data = "", []
        elif line.startswith("event: "):
            event = line[7:]
        elif line.startswith("data: "):
            data.append(line[6:])


def ready(row, replicas):
    return (
        row["key"] == "applications/luncur-trial-apps/hello"
        and row["phase"] == "Ready"
        and row["desired"] == replicas
        and row["available"] == replicas
    )


with urllib.request.urlopen("http://127.0.0.1:18080/events", timeout=20) as response:
    assert response.headers.get_content_type() == "text/event-stream"
    stream = events(response)
    deadline = time.monotonic() + 90
    initialized = False
    for name, payload in stream:
        rows = payload["rows"] if name == "snapshot" else [payload] if name == "upsert" else []
        if any(ready(row, 1) for row in rows):
            initialized = True
            break
        if time.monotonic() > deadline:
            break
    assert initialized, "Initial Ready hello not visible"
    subprocess.run(
        [
            "kubectl", "-n", "luncur-trial-apps", "patch", "application", "hello",
            "--type=merge", "-p", '{"spec":{"replicas":2}}',
        ],
        check=True,
        timeout=30,
    )
    deadline = time.monotonic() + 120
    for name, payload in stream:
        if name == "upsert" and ready(payload, 2):
            print("Live SSE scale update: 1 -> 2 Ready replicas")
            break
        if time.monotonic() > deadline:
            raise RuntimeError("Ready scaling update timed out")
    else:
        raise RuntimeError("SSE stream closed before scaling update")
