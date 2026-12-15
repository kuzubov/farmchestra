"""Small software renderer for the demo pictures: coloured meshes on a build plate, seen from above at an angle.

render(parts, size) -> RGB numpy image; parts are (vertices Nx3, triangles Mx3, "#RRGGBB").
"""
import math

import numpy as np


def _hex(c):
    c = c.lstrip("#")
    return np.array([int(c[i:i + 2], 16) for i in (0, 2, 4)], float) / 255


def render(parts, size=512, bed=None, bg="#20252c", ss=2):
    n = size * ss
    yaw, elev = math.radians(-30), math.radians(50)
    rz = np.array([[math.cos(yaw), -math.sin(yaw), 0], [math.sin(yaw), math.cos(yaw), 0], [0, 0, 1]])
    # Screen x, screen up (far parts higher, tall parts higher), depth towards the viewer.
    view = np.array([[1, 0, 0], [0, math.sin(elev), math.cos(elev)], [0, -math.cos(elev), math.sin(elev)]])
    rot = view @ rz

    allv = np.vstack([p[0] for p in parts])
    lo, hi = allv.min(0), allv.max(0)
    centre = (lo + hi) / 2
    centre[2] = 0
    if bed is None:
        span = max(hi[0] - lo[0], hi[1] - lo[1]) * 0.5 + 15
        bed = (centre[0] - span, centre[1] - span, centre[0] + span, centre[1] + span)

    # Bed as two triangles, grid drawn as thin quads.
    bx0, by0, bx1, by1 = bed
    scene = [(np.array([[bx0, by0, -0.05], [bx1, by0, -0.05], [bx1, by1, -0.05], [bx0, by1, -0.05]]),
              np.array([[0, 1, 2], [0, 2, 3]]), "#3a414b", True)]
    step = 20.0
    g = bx0 + step
    while g < bx1:
        scene.append((np.array([[g - 0.3, by0, 0], [g + 0.3, by0, 0], [g + 0.3, by1, 0], [g - 0.3, by1, 0]]),
                      np.array([[0, 1, 2], [0, 2, 3]]), "#4a525e", True))
        g += step
    g = by0 + step
    while g < by1:
        scene.append((np.array([[bx0, g - 0.3, 0], [bx1, g - 0.3, 0], [bx1, g + 0.3, 0], [bx0, g + 0.3, 0]]),
                      np.array([[0, 1, 2], [0, 2, 3]]), "#4a525e", True))
        g += step
    scene += [(v, t, c, False) for v, t, c in parts]

    pts = [(rot @ (v - centre).T).T for v, _, _, _ in scene]
    allp = np.vstack(pts)
    pmin, pmax = allp[:, :2].min(0), allp[:, :2].max(0)
    scale = 0.9 * n / max(pmax - pmin)
    off = (n - (pmax - pmin) * scale) / 2

    img = np.empty((n, n, 3))
    img[:] = _hex(bg)
    zbuf = np.full((n, n), -np.inf)
    light = np.array([-0.4, -0.5, 0.75])
    light /= np.linalg.norm(light)

    for (v, tris, col, flat), p in zip(scene, pts):
        base = _hex(col)
        sx = (p[:, 0] - pmin[0]) * scale + off[0]
        sy = n - ((p[:, 1] - pmin[1]) * scale + off[1])
        depth = p[:, 2]
        for a, b, c in tris:
            nrm = np.cross(v[b] - v[a], v[c] - v[a])
            ln = np.linalg.norm(nrm)
            if ln == 0:
                continue
            nrm /= ln
            shade = 1.0 if flat else 0.35 + 0.65 * max(0.0, float(nrm @ light))
            x = np.array([sx[a], sx[b], sx[c]])
            y = np.array([sy[a], sy[b], sy[c]])
            z = np.array([depth[a], depth[b], depth[c]])
            x0, x1 = int(max(0, math.floor(x.min()))), int(min(n - 1, math.ceil(x.max())))
            y0, y1 = int(max(0, math.floor(y.min()))), int(min(n - 1, math.ceil(y.max())))
            if x0 > x1 or y0 > y1:
                continue
            den = (y[1] - y[2]) * (x[0] - x[2]) + (x[2] - x[1]) * (y[0] - y[2])
            if abs(den) < 1e-9:
                continue
            gx, gy = np.meshgrid(np.arange(x0, x1 + 1) + 0.5, np.arange(y0, y1 + 1) + 0.5)
            w0 = ((y[1] - y[2]) * (gx - x[2]) + (x[2] - x[1]) * (gy - y[2])) / den
            w1 = ((y[2] - y[0]) * (gx - x[2]) + (x[0] - x[2]) * (gy - y[2])) / den
            w2 = 1 - w0 - w1
            inside = (w0 >= 0) & (w1 >= 0) & (w2 >= 0)
            if not inside.any():
                continue
            zz = w0 * z[0] + w1 * z[1] + w2 * z[2]
            sub = zbuf[y0:y1 + 1, x0:x1 + 1]
            win = inside & (zz > sub)
            sub[win] = zz[win]
            img[y0:y1 + 1, x0:x1 + 1][win] = base * shade
    img = img.reshape(size, ss, size, ss, 3).mean(axis=(1, 3))
    return (np.clip(img, 0, 1) * 255).astype(np.uint8)
