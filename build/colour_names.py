#!/usr/bin/env python3
"""Writes web/src/lib/colourTable.ts: colour names and their hex, for the colour picker.

The farm itself never goes online, so the table is made here, from copies of open data:

    git clone --depth 1 https://github.com/OpenFilamentCollective/open-filament-database ofd
    git clone --depth 1 https://github.com/Donkie/SpoolmanDB spoolmandb
    colornames.bestof.csv of the npm package color-name-list, https://xkcd.com/color/rgb.txt as xkcd.txt
    python build/colour_names.py <folder with these four>

A name many makers use gets the colour in the middle of theirs. Filament names come first, then the
general lists for names no maker in the data uses.
"""
import collections
import glob
import json
import os
import re
import sys
import unicodedata

OUT = "web/src/lib/colourTable.ts"
COMMON = 4  # used by this many makers: also offered as the name of a picked colour

# Not a part of the colour. The same list is in web/src/lib/colours.ts (FINISH).
FINISH = set("""silk silky matte matt satin glossy gloss shiny basic standard premium pro plus tough hyper
    rapid high speed hs hf pla petg pctg abs asa tpu pa pc filament color colour translucent transparent
    metallic metal opaque solid""".split())
# Spools of several colours: no single hex is right.
MIXED = re.compile(r"\b(dual|tri|two|three|bi|multi\w*|rainbow|gradient|co ?extru\w*|duo|triple|quad\w*|mix\w*|random"
                   r"|assorted|chang\w*|chameleon|to|and|with)\b")
# "Black Purple" is a spool of two colours, "Blue Green" one between the two.
BASE = set("black white grey silver gold copper red orange yellow green blue purple violet pink brown".split())
BETWEEN = [set(p.split("-")) for p in (
    "blue-green green-yellow yellow-orange orange-red red-pink pink-purple purple-blue violet-blue red-purple red-violet "
    "red-brown orange-brown yellow-brown green-brown grey-blue grey-green grey-brown grey-white grey-silver yellow-gold "
    "pink-gold red-copper copper-brown purple-violet orange-pink").split()]
# Says how, not which colour.
NO_COLOUR = set("default light dark bright deep pure true warm cold cool neon pastel fluorescent luminous glow".split())
# Known, but not offered as the name of a colour.
NOT_USUAL = {"natur", "lila", "rot", "blau", "gelb", "schwarz", "silber", "weiss", "wasserblau", "polymaker teal", "lw black",
             "very peri"}
# Fixed, so that they match what is in most stocks already.
FIXED = {"white": "FFFFFF", "weiss": "FFFFFF", "black": "000000", "schwarz": "000000"}


def words(name):
    s = unicodedata.normalize("NFKD", name.replace("\u00df", "ss")).encode("ascii", "ignore").decode().lower().replace("'", "")
    return [("grey" if w == "gray" else w) for w in re.findall(r"[a-z0-9]+", s)]


def key(name):
    w = words(name)
    return " ".join([x for x in w if x not in FINISH] or w)


def lab(h):
    c = [int(h[i:i + 2], 16) / 255 for i in (0, 2, 4)]
    r, g, b = [v / 12.92 if v <= 0.04045 else ((v + 0.055) / 1.055) ** 2.4 for v in c]
    x, y, z = ((0.4124 * r + 0.3576 * g + 0.1805 * b) / 0.95047, 0.2126 * r + 0.7152 * g + 0.0722 * b,
               (0.0193 * r + 0.1192 * g + 0.9505 * b) / 1.08883)
    fx, fy, fz = [t ** (1 / 3) if t > 216 / 24389 else (24389 / 27 * t + 16) / 116 for t in (x, y, z)]
    return 116 * fy - 16, 500 * (fx - fy), 200 * (fy - fz)


def middle(hexes):
    """The colour with the least distance to all the others."""
    labs = [(h, lab(h)) for h in sorted(hexes)]
    return min(labs, key=lambda a: sum(sum((p - q) ** 2 for p, q in zip(a[1], b[1])) ** 0.5 for b in labs))[0]


def ofd(root):
    for path in glob.glob(os.path.join(root, "ofd", "data", "**", "variant.json"), recursive=True):
        with open(path, encoding="utf-8") as f:
            d = json.load(f)
        maker = os.path.relpath(path, os.path.join(root, "ofd", "data")).split(os.sep)[0]
        if isinstance(d.get("color_hex"), str):
            yield maker, d["name"], d["color_hex"]


def spoolmandb(root):
    for path in glob.glob(os.path.join(root, "spoolmandb", "filaments", "*.json")):
        with open(path, encoding="utf-8") as f:
            d = json.load(f)
        for fil in d["filaments"]:
            for c in fil["colors"]:
                if c.get("hex"):
                    yield d["manufacturer"], c["name"], c["hex"]


def general(root):
    with open(os.path.join(root, "xkcd.txt"), encoding="utf-8") as f:
        for line in f:
            p = line.strip().split("\t")
            if len(p) >= 2 and not line.startswith("#"):
                yield p[0], p[1]
    with open(os.path.join(root, "colornames.bestof.csv"), encoding="utf-8") as f:
        for line in list(f)[1:]:
            name, h = line.strip().rsplit(",", 1)
            yield name, h


def clean(h):
    h = h.strip().lstrip("#").upper()[:6]
    return h if re.fullmatch(r"[0-9A-F]{6}", h) else ""


def main():
    root = sys.argv[1]
    found = collections.defaultdict(lambda: collections.defaultdict(set))  # name -> maker -> colours
    for maker, name, h in [*ofd(root), *spoolmandb(root)]:
        k, h = key(name), clean(h)
        n = k.split()
        if not h or not n or "/" in name or len(n) > 4 or len(k) > 32 or re.search(r"\d", k) or MIXED.search(" ".join(words(name))):
            continue
        if k in NO_COLOUR or (len(n) > 1 and set(n) <= BASE and set(n) not in BETWEEN):
            continue
        # Pure white and black are often only a placeholder in the data.
        if h == "FFFFFF" and not re.search(r"white|clear|natural|snow|ivory|crystal|ice", k):
            continue
        if h == "000000" and not re.search(r"black|carbon|onyx|obsidian|night|coal|noir", k):
            continue
        found[k][re.sub(r"[^a-z0-9]", "", maker.lower())].add(h)

    rows = []
    for k, makers in found.items():
        rows.append((-len(makers), k, FIXED.get(k) or middle([middle(v) for v in makers.values()])))
    rows.sort()
    rest = {}
    for name, h in general(root):
        k = key(name)
        if k and k not in found and k not in rest and clean(h) and len(k) <= 32:
            rest[k] = clean(h)

    parts = {
        "common": [k + " " + h for n, k, h in rows if -n >= COMMON and k not in NOT_USUAL],
        "filament": [k + " " + h for n, k, h in rows if -n < COMMON or k in NOT_USUAL],
        "general": [k + " " + h for k, h in sorted(rest.items())],
    }
    with open(OUT, "w", encoding="ascii", newline="\n") as f:
        f.write("// Generated by build/colour_names.py; do not edit by hand. One \"name RRGGBB\" per line, the most used first.\n"
                "// Data: Open Filament Database (openfilamentdatabase.org), SpoolmanDB, color-name-list (all MIT) and the\n"
                "// xkcd colour survey (CC0); licenses in THIRD_PARTY_NOTICES.md.\n")
        for name, lines in parts.items():
            f.write("\nexport const " + name + " = `" + "\n".join(lines) + "`;\n")
    print({n: len(v) for n, v in parts.items()}, os.path.getsize(OUT), "bytes")


if __name__ == "__main__":
    main()
