#!/usr/bin/env python3
"""Checks that every theme of web/public/themes.css is readable: text, dim text, links and state colours on the
panels, and the text on filled buttons, need a contrast of 4.5 (WCAG AA). The colours that "dark" had before
there were themes are kept as they are and listed in KEPT.

    python build/check_themes.py
"""
import pathlib
import re
import sys

CSS = pathlib.Path(__file__).resolve().parent.parent / "web" / "public" / "themes.css"
KEPT = {"dark"}  # has no block of its own: it is the base block
ON_SURFACE = ["text", "text-dim", "link", "accent", "ok", "warn", "danger", "teal", "st-printing", "st-paused",
              "st-preparing", "st-failed", "st-finished", "st-idle", "st-calibrating", "st-bed"]
PAIRS = [(n, "surface") for n in ON_SURFACE] + [
    ("text", "bg"), ("text-dim", "bg"), ("text", "surface-2"), ("text-dim", "surface-2"), ("text", "selected"),
    ("text-dim", "selected"), ("on-accent", "accent"), ("on-danger", "danger"), ("on-warn", "warn"),
    ("on-st-bed", "st-bed")]


def luminance(c):
    c = c.lstrip("#")
    if len(c) == 3:
        c = "".join(x * 2 for x in c)
    v = [int(c[i:i + 2], 16) / 255 for i in (0, 2, 4)]
    v = [x / 12.92 if x <= 0.04045 else ((x + 0.055) / 1.055) ** 2.4 for x in v]
    return 0.2126 * v[0] + 0.7152 * v[1] + 0.0722 * v[2]


def contrast(a, b):
    a, b = sorted((luminance(a), luminance(b)), reverse=True)
    return (a + 0.05) / (b + 0.05)


css = re.sub(r"/\*.*?\*/", "", CSS.read_text(encoding="utf-8"), flags=re.S)
blocks = {}
for sel, body in re.findall(r"([^{}]+)\{([^{}]*)\}", css):
    colours = dict(re.findall(r"--([a-z0-9-]+):\s*(#[0-9a-fA-F]{3,6})\s*;", body))
    if "$='-night'" in sel:
        blocks["night"] = (colours, False)
    for name in re.findall(r"\[data-(?:theme|tone)='([a-z-]+)'\]", sel):
        tone = "tone:" + name if "data-tone" in sel else name
        blocks[tone] = (colours, "color-scheme: light" in body)

themes = re.findall(r"id: '([a-z-]+)', name: '[^']+', tone: '(light|dark)'",
                    (CSS.parent / "theme.js").read_text(encoding="utf-8"))
js = (CSS.parent / "theme.js").read_text(encoding="utf-8")
for scene in re.findall(r"^    \['([a-z]+)', '[^']+'\],$", js, flags=re.M):
    if scene != "season":  # stands for one of the four
        themes += [(scene + "-day", "light"), (scene + "-night", "dark")]
bad = 0
for theme, tone in themes:
    if theme not in blocks and theme not in KEPT:
        print(f"{theme}: no block in themes.css")
        bad += 1
        continue
    v = dict(blocks["tone:dark"][0])
    if tone == "light":
        v.update(blocks["tone:light"][0])
    if theme.endswith("-night"):
        v.update(blocks["night"][0])
    v.update(blocks.get(theme, ({},))[0])
    for a, b in PAIRS:
        c = contrast(v[a], v[b])
        if c < 4.5:
            kept = theme in KEPT
            print(f"{theme}: --{a} on --{b} {c:.2f}{' (kept)' if kept else ''}")
            bad += not kept
print(f"{len(themes)} themes, {bad} problems")
sys.exit(bad > 0)
