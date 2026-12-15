#!/usr/bin/env python3
"""Makes the simple, made-up models of the demo farm (site screenshots) as STL files.

    python site/demo/make_models.py <out dir>

Needs numpy and manifold3d (pip install numpy manifold3d).
"""
import math
import os
import struct
import sys

import numpy as np
from manifold3d import CrossSection, Manifold


def stl(path, man):
    mesh = man.to_mesh()
    v = np.asarray(mesh.vert_properties)[:, :3]
    t = np.asarray(mesh.tri_verts)
    with open(path, "wb") as f:
        f.write(b"demo".ljust(80, b" "))
        f.write(struct.pack("<I", len(t)))
        for a, b, c in t:
            p, q, r = v[a], v[b], v[c]
            n = np.cross(q - p, r - p)
            ln = np.linalg.norm(n)
            n = n / ln if ln else n
            f.write(struct.pack("<12fH", *n, *p, *q, *r, 0))


def polygon(n, r, rot=0.0):
    return CrossSection([[(r * math.cos(rot + 2 * math.pi * i / n), r * math.sin(rot + 2 * math.pi * i / n))
                          for i in range(n)]])


def planter(width):
    """Hexagonal planter, slightly wider at the top, with a drain hole."""
    h = width * 0.85
    r0, r1 = width / 2 * 0.82, width / 2
    outer = Manifold.extrude(polygon(6, r0), h, scale_top=(r1 / r0, r1 / r0))
    inner = Manifold.extrude(polygon(6, r0 - 3), h, scale_top=((r1 - 3) / (r0 - 3),) * 2).translate((0, 0, 3))
    hole = Manifold.cylinder(10, 5, circular_segments=32).translate((0, 0, -1))
    return outer - inner - hole


def coaster():
    """Round coaster: base and a raised hexagon pattern (second colour)."""
    base = Manifold.cylinder(4, 45, circular_segments=96)
    cells = []
    step = 12.0
    for i in range(-5, 6):
        for j in range(-5, 6):
            x = i * step * 0.866
            y = j * step + (i % 2) * step / 2
            if math.hypot(x, y) < 34:
                ring = polygon(6, 5.2, math.pi / 6) - polygon(6, 4.0, math.pi / 6)
                cells.append(ring.translate((x, y)))
    pattern = Manifold.extrude(CrossSection.compose(cells), 1.2)
    rim = Manifold.extrude(CrossSection.circle(45, 96) - CrossSection.circle(41, 96), 1.2)
    return base, (pattern + rim).translate((0, 0, 4))


def cable_clip(d):
    """C-shaped clip for a cable of diameter d, on a flat foot."""
    ring = CrossSection.circle(d / 2 + 2, 48) - CrossSection.circle(d / 2, 48)
    gap = CrossSection.square((d * 0.7, d + 4)).translate((-d * 0.35, 0))
    shape = (ring - gap).translate((0, d / 2 + 1.5)) + CrossSection.square((d + 10, 2)).translate((-(d + 10) / 2, 0))
    return Manifold.extrude(shape, 8)


def phone_stand():
    """Side profile of a phone stand, extruded to its width."""
    prof = CrossSection([[(0, 0), (80, 0), (80, 6), (24, 6), (60, 70), (54, 73), (14, 6), (6, 6), (6, 16), (0, 16)]])
    return Manifold.extrude(prof, 70).rotate((90, 0, 0))


def gear(teeth, module=2.0, thick=6.0, hole=5.0):
    r = teeth * module / 2
    pts = []
    for i in range(teeth * 4):
        a = 2 * math.pi * i / (teeth * 4)
        rr = r + module if i % 4 in (1, 2) else r - 1.25 * module
        pts.append((rr * math.cos(a), rr * math.sin(a)))
    g = Manifold.extrude(CrossSection([pts]), thick)
    return g - Manifold.cylinder(thick + 2, hole / 2, circular_segments=32).translate((0, 0, -1))


def main():
    out = sys.argv[1] if len(sys.argv) > 1 else "models"
    os.makedirs(out, exist_ok=True)
    for name, w in (("planter_s", 70), ("planter_m", 90), ("planter_l", 120)):
        stl(os.path.join(out, name + ".stl"), planter(w))
    base, top = coaster()
    stl(os.path.join(out, "coaster_base.stl"), base)
    stl(os.path.join(out, "coaster_top.stl"), top)
    for d in (5, 8):
        stl(os.path.join(out, "clip_%dmm.stl" % d), cable_clip(d))
    stl(os.path.join(out, "phone_stand.stl"), phone_stand())
    for t in (12, 20, 32):
        stl(os.path.join(out, "gear_%d.stl" % t), gear(t))
    print("models in", out)


if __name__ == "__main__":
    main()
