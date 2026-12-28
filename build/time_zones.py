#!/usr/bin/env python3
"""Writes web/public/zones.js: where the city of every time zone lies, for sunrise and sunset in the browser.

The data is the IANA time zone database (public domain), as installed with the Python package tzdata:

    pip install tzdata
    python build/time_zones.py
"""
import importlib.resources
import re

OUT = "web/public/zones.js"
data = importlib.resources.files("tzdata") / "zoneinfo"


def degrees(s):
    """"+5230" or "+521622" (ddmm[ss], longitude dddmm[ss]) as degrees."""
    sign = -1 if s[0] == "-" else 1
    d = s[1:]
    n = len(d) - (4 if len(d) >= 6 else 2)  # digits of the whole degrees
    sec = int(d[n + 2:] or 0)
    return sign * (int(d[:n]) + int(d[n:n + 2]) / 60 + sec / 3600)


zones = {}
for line in (data / "zone.tab").read_text(encoding="utf-8").splitlines():
    if line.startswith("#"):
        continue
    _, at, name = line.split("\t")[:3]
    lat, lon = re.fullmatch(r"([+-]\d+)([+-]\d+)", at).groups()
    zones[name] = f"{degrees(lat):.1f} {degrees(lon):.1f}"

# Browsers still use old names: Europe/Kiev, Asia/Calcutta.
links = {}
for line in (data / "tzdata.zi").read_text(encoding="utf-8").splitlines():
    if line.startswith("L "):
        _, target, name = line.split()
        links[name] = target
alias = {}
for name, target in sorted(links.items()):
    while target not in zones and target in links:
        target = links[target]
    if name not in zones and target in zones:
        alias[name] = target

version = (data / "tzdata.zi").read_text(encoding="utf-8").split("\n")[0].replace("# version", "").strip()
with open(OUT, "w", encoding="ascii", newline="\n") as f:
    f.write(f"// Made by build/time_zones.py from the IANA time zone database {version} (public domain); do not edit.\n")
    f.write("// Zone, latitude and longitude of its city; then old names of zones.\n")
    f.write("window.farmZones = {\n  at: `" + "\n".join(f"{k} {v}" for k, v in sorted(zones.items())) + "`,\n")
    f.write("  alias: `" + "\n".join(f"{k} {v}" for k, v in alias.items()) + "`,\n};\n")
print(f"wrote {OUT}: {len(zones)} zones, {len(alias)} old names")
