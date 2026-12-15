#!/usr/bin/env python3
"""Spreads the demo farm's print history over the past days, as if the farm had worked every day.

The demo prints are made fast (FARM_MOCK_SPEED) through the real queue; this moves them in time. Jobs of
finished tasks fill the past DAYS days of every printer (repeated as often as needed), jobs of open tasks go
to this morning. Prints not finished are dropped.
The farm server must be stopped.

    python site/demo/history.py <farm.db> [days]
"""
import datetime as dt
import random
import sqlite3
import sys

DB = sys.argv[1]
DAYS = int(sys.argv[2]) if len(sys.argv) > 2 else 12
random.seed(7)

TZ = dt.timezone(dt.timedelta(hours=1))
NOW = dt.datetime.now(TZ).replace(second=0, microsecond=0)
TODAY = NOW.replace(hour=0, minute=0)
OPEN_H, CLOSE_H = 8, 21  # the workshop: prints start from 8:00, none starts after 21:00


def iso(t):
    return t.astimezone(dt.timezone.utc).strftime("%Y-%m-%dT%H:%M:%S.0000000Z")


def main():
    c = sqlite3.connect(DB)
    c.row_factory = sqlite3.Row
    cols = [r[1] for r in c.execute("PRAGMA table_info(print_jobs)")]
    fcols = [r[1] for r in c.execute("PRAGMA table_info(job_filaments)")]
    jobs = [dict(r) for r in c.execute("SELECT * FROM print_jobs WHERE ended_at IS NOT NULL ORDER BY id")]
    done_tasks = {r[0] for r in c.execute("SELECT id FROM tasks WHERE status = 'done'")}
    printers = sorted({j["printer_id"] for j in jobs})

    old = [j for j in jobs if j["task_id"] in done_tasks]
    new = [j for j in jobs if j["task_id"] not in done_tasks]

    # Past days: every printer works through its jobs one after the other.
    plan = []  # (job, start, end, cleared)
    first_day = TODAY - dt.timedelta(days=DAYS)
    for pid in printers:
        mine = [j for j in old if j["printer_id"] == pid]
        if not mine:
            continue
        day = first_day
        t = day.replace(hour=OPEN_H, minute=random.randint(5, 50))
        while day < TODAY:
            j = random.choice(mine)
            if random.random() < 0.15:
                t += dt.timedelta(minutes=random.randint(60, 240))  # nothing to print for a while
            if t.hour >= CLOSE_H or t.date() != day.date():
                day += dt.timedelta(days=1)
                if random.random() < 0.12:
                    day += dt.timedelta(days=1)  # a day off for this printer
                t = day.replace(hour=OPEN_H, minute=random.randint(5, 50))
            if day >= TODAY:
                break
            dur = dt.timedelta(seconds=j["printer_time_s"] or j["est_time_s"] or 3600)
            end = t + dur
            if end.hour >= 7 and end.hour < 20 and end.date() == t.date():
                cleared = end + dt.timedelta(minutes=random.randint(3, 50))
            else:  # ends in the evening or at night: cleared next morning
                cleared = (t + dt.timedelta(days=1)).replace(hour=OPEN_H, minute=random.randint(0, 25))
                if cleared < end:
                    cleared = end + dt.timedelta(minutes=20)
            plan.append((j, t, end, cleared))
            t = cleared + dt.timedelta(minutes=random.randint(2, 8))

    # This morning: the open tasks' prints.
    for pid in printers:
        t = TODAY.replace(hour=OPEN_H, minute=random.randint(0, 30))
        for j in [j for j in new if j["printer_id"] == pid]:
            dur = dt.timedelta(seconds=j["printer_time_s"] or j["est_time_s"] or 3600)
            end = t + dur
            cleared = end + dt.timedelta(minutes=random.randint(4, 30))
            if cleared > NOW - dt.timedelta(minutes=5):
                break
            plan.append((j, t, end, cleared))
            t = cleared + dt.timedelta(minutes=random.randint(2, 6))

    # Write: a copy of the job per plan entry; the original rows go.
    filaments = {}
    for r in c.execute("SELECT * FROM job_filaments"):
        filaments.setdefault(r["job_id"], []).append(dict(r))
    c.execute("DELETE FROM job_filaments")
    c.execute("DELETE FROM print_jobs")
    c.execute("DELETE FROM printer_events WHERE kind NOT IN ('plate')")
    c.execute("DELETE FROM printer_bed")
    plan.sort(key=lambda p: p[1])
    events = []
    for j, start, end, cleared in plan:
        row = dict(j)
        old_id = row.pop("id")
        row["started_at"], row["ended_at"] = iso(start), iso(end)
        keys = list(row)
        cur = c.execute("INSERT INTO print_jobs (%s) VALUES (%s)" % (",".join(keys), ",".join("?" * len(keys))),
                        [row[k] for k in keys])
        for f in filaments.get(old_id, []):
            f = dict(f)
            f["job_id"] = cur.lastrowid
            c.execute("INSERT INTO job_filaments (%s) VALUES (%s)" % (",".join(fcols), ",".join("?" * len(fcols))),
                      [f[k] for k in fcols])
        events += [(j["printer_id"], start, "print_started", "print started: " + j["name"]),
                   (j["printer_id"], end, "print_finished", "print finished: " + j["name"]),
                   (j["printer_id"], cleared, "bed_clear", "bed cleared, ready for the next print")]

    # Printers on in the working hours, the farm server too.
    c.execute("DELETE FROM server_runs")
    day = first_day
    while day <= TODAY:
        on = day.replace(hour=7, minute=45)
        off = day.replace(hour=22, minute=30) if day < TODAY else NOW
        c.execute("INSERT INTO server_runs (started_at, seen_at) VALUES (?, ?)", (iso(on), iso(off)))
        for pid in printers:
            events.append((pid, on + dt.timedelta(minutes=3), "online", "printer connected"))
            if day < TODAY:
                events.append((pid, off - dt.timedelta(minutes=5), "offline", "printer disconnected"))
        day += dt.timedelta(days=1)
    events.sort(key=lambda e: e[1])
    c.executemany("INSERT INTO printer_events (printer_id, ts, kind, message) VALUES (?, ?, ?, ?)",
                  [(p, iso(t), k, m) for p, t, k, m in events])

    # Tasks: the finished ones were made and done in the past, the open ones yesterday.
    for tid, in c.execute("SELECT id FROM tasks").fetchall():
        times = [p[1] for p in plan if p[0]["task_id"] == tid]
        if tid in done_tasks and times:
            c.execute("UPDATE tasks SET created_at = ?, done_at = ? WHERE id = ?",
                      (iso(min(times) - dt.timedelta(hours=2)), iso(max(p[3] for p in plan if p[0]["task_id"] == tid)), tid))
            n = len(times)
            c.execute("UPDATE task_plates SET copies = ?, done = ? WHERE task_id = ?", (n, n, tid))
        else:
            c.execute("UPDATE tasks SET created_at = ? WHERE id = ?", (iso(TODAY - dt.timedelta(hours=7)), tid))
    for table, col in (("purchases", "created_at"),):
        c.execute("UPDATE %s SET %s = bought_on || 'T10:00:00.0000000Z'" % (table, col))
    c.commit()
    print(len(plan), "jobs from", first_day.date(), "to", NOW)


if __name__ == "__main__":
    main()
