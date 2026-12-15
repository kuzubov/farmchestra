#!/usr/bin/env python3
"""Plays the operator on the demo farm: starts the next queue plate on every free printer, as the queue
proposes, and clears the bed of finished prints. Run the demo server with FARM_MOCK_SPEED (e.g. 600) to
get history fast.

    python site/demo/run.py <rounds> [farm url] [--leave-bed N]

--leave-bed N: the last N finished prints stay on the bed (for screenshots of "remove print").
--start-only LABEL: start plates on every free printer but the one with that label, wait for nothing.
"""
import json
import sys
import time
import urllib.error
import urllib.request

args = [a for i, a in enumerate(sys.argv[1:], 1)
        if not a.startswith("--") and sys.argv[i - 1] not in ("--leave-bed", "--start-only")]
ROUNDS = int(args[0]) if args else 1
URL = args[1] if len(args) > 1 else "http://127.0.0.1:8090"
LEAVE = int(sys.argv[sys.argv.index("--leave-bed") + 1]) if "--leave-bed" in sys.argv else 0


def call(method, path, body=None):
    data = None if body is None else json.dumps(body).encode()
    req = urllib.request.Request(URL + path, data=data, method=method, headers={"Content-Type": "application/json"})
    try:
        with urllib.request.urlopen(req, timeout=900) as r:
            return json.loads(r.read() or b"null")
    except urllib.error.HTTPError as e:
        return {"ok": False, "error": e.read().decode()[:300]}


def start_free(skip=""):
    """Starts one plate on every free, ready printer. Returns how many were started."""
    started, busy = 0, set()
    for task in call("GET", "/api/queue")["tasks"]:
        if task.get("status") not in ("queued", "printing", "open", "active", None):
            continue
        for pr in task.get("printers") or []:
            if pr["label"] == skip or pr["printer_id"] in busy or not pr.get("free") or not pr.get("ready"):
                continue
            for pl in pr.get("plates") or []:
                chk = pl.get("check") or {}
                if not chk.get("ok"):
                    continue
                slots = {}
                for f in chk.get("filaments") or []:
                    if f.get("tray"):
                        slots[str(f["slot"])] = f["tray"]
                res = call("POST", "/api/queue/start", {"printer_id": pr["printer_id"], "task_id": task["id"],
                                                        "plate": pl["plate"], "slots": slots})
                ok = res.get("ok", True) if isinstance(res, dict) else True
                print("start task", task["id"], "plate", pl["plate"], "on", pr["label"], "ok" if ok else res)
                if ok:
                    busy.add(pr["printer_id"])
                    started += 1
                    break
    return started


def clear_beds(leave):
    cleared = 0
    printers = call("GET", "/api/printers")
    waiting = [p for p in printers if p.get("bed_job")]
    waiting.sort(key=lambda p: p["bed_job"].get("ended_at", ""))
    for p in waiting[:max(0, len(waiting) - leave)]:
        call("POST", "/api/printers/%s/bed-clear" % p["id"], {})
        cleared += 1
    return cleared


def main():
    if "--start-only" in sys.argv:
        start_free(sys.argv[sys.argv.index("--start-only") + 1])
        return
    for r in range(ROUNDS):
        n = start_free()
        print("round", r + 1, "started", n)
        # Wait until every printer has finished.
        # The queue is asked too, so it sees the sped-up prints start before they end.
        while any(p["state"] in ("printing", "paused") for p in call("GET", "/api/printers")):
            call("GET", "/api/queue")
            time.sleep(1)
        time.sleep(4)
        clear_beds(LEAVE if r == ROUNDS - 1 else 0)


if __name__ == "__main__":
    main()
