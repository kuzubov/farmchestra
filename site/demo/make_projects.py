#!/usr/bin/env python3
"""Builds the slicer projects (Bambu Studio 3MF) of the demo farm from the STL models, with
plate pictures in the right colours.

    python site/demo/make_projects.py <models dir> <out dir>

Needs Bambu Studio (its command line makes the projects) and numpy, Pillow.
"""
import io
import json
import os
import re
import subprocess
import sys
import xml.etree.ElementTree as ET
import zipfile

import numpy as np
from PIL import Image

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from render import render  # noqa: E402

BAMBU = r"C:\Program Files\Bambu Studio\bambu-studio.exe"
PROFILES = r"C:\Program Files\Bambu Studio\resources\profiles\BBL"
MODEL = "H2S"

WHITE, BLACK, BLUE, ORANGE, GREEN, RED = "#F2F0EB", "#1C1C1C", "#1E88E5", "#FF7A00", "#43A047", "#E53935"

# product, variant, file name, colours of filaments 1.., plates: name -> [(stl, count, filament, assembled with)]
PROJECTS = [
    ("Hex Planter", "S 70mm", "hex_planter_s", [GREEN], [("planter", [("planter_s", 4, 1)])]),
    ("Hex Planter", "M 90mm", "hex_planter_m", [GREEN], [("planter", [("planter_m", 2, 1)])]),
    ("Hex Planter", "L 120mm", "hex_planter_l", [GREEN], [("planter", [("planter_l", 1, 1)])]),
    ("Hex Coaster", "Set of 4", "hex_coaster_4", [WHITE, BLUE],
     [("coasters", [("coaster_base", 4, 1, "coaster_top", 2)])]),
    ("Cable Clip", "5mm", "cable_clip_5", [BLACK], [("clips", [("clip_5mm", 24, 1)])]),
    ("Cable Clip", "8mm", "cable_clip_8", [BLACK], [("clips", [("clip_8mm", 20, 1)])]),
    ("Phone Stand", "Standard", "phone_stand", [ORANGE], [("stands", [("phone_stand", 2, 1)])]),
    ("Gear Kit", "Classic", "gear_kit", [RED, WHITE],
     [("big gears", [("gear_32", 2, 1)]), ("small gears", [("gear_20", 3, 2), ("gear_12", 4, 2)])]),
]


def filament_preset(i, colour, tmp):
    """A copy of a system PLA preset per filament (Basic, Matte, ...): the command line merges equal presets."""
    kind = ("Bambu PLA Basic", "Bambu PLA Matte")[i % 2]
    with open(os.path.join(PROFILES, "filament", "%s @BBL %s.json" % (kind, MODEL))) as f:
        preset = json.load(f)
    preset["default_filament_colour"] = [colour]
    path = os.path.join(tmp, "filament_%d.json" % i)
    with open(path, "w") as f:
        json.dump(preset, f, indent=1)
    return path


def flat_filament(name):
    """A system filament preset with everything it inherits, as the slicer sees it."""
    path = os.path.join(PROFILES, "filament", name + ".json")
    with open(path) as f:
        preset = json.load(f)
    out = flat_filament(preset["inherits"]) if preset.get("inherits") else {}
    out.update(preset)
    return out


def fill_filaments(s):
    """The command line writes the settings of one filament only, some of them wrong (density 0): take every
    filament's own values from its preset."""
    names = s["filament_settings_id"]
    n = len(names)
    flats = [flat_filament(name) for name in names]
    for key, val in list(s.items()):
        if not isinstance(val, list) or len(val) != 1:
            continue
        if all(key in f for f in flats):
            vals = [f[key] for f in flats]
            s[key] = [v[0] if isinstance(v, list) else v for v in vals]
        elif key.startswith("filament_") and key not in ("filament_settings_id",):
            s[key] = val * n
    # Purge amounts between every two filaments (n x n) and load/unload of each (2 n).
    s["flush_volumes_matrix"] = ["0" if i == j else "280" for i in range(n) for j in range(n)]
    s["flush_volumes_vector"] = ["140"] * (2 * n)
    return s


def build(models, out, product, variant, fname, colours, plates):
    tmp = os.path.join(out, "_tmp")
    os.makedirs(tmp, exist_ok=True)
    asm = {"plates": []}
    index = 1
    for name, objs in plates:
        objects = []
        for o in objs:
            stl, count, fil = o[0], o[1], o[2]
            idx = list(range(index, index + count))
            index += count
            objects.append({"path": os.path.join(models, stl + ".stl"), "count": count, "filaments": [fil] * count,
                            "assemble_index": idx, "pos_x": [0] * count, "pos_y": [0] * count, "pos_z": [0] * count})
            if len(o) > 3:
                objects.append({"path": os.path.join(models, o[3] + ".stl"), "count": count,
                                "filaments": [o[4]] * count, "assemble_index": idx, "pos_x": [0] * count,
                                "pos_y": [0] * count, "pos_z": [0] * count})
        asm["plates"].append({"plate_name": name, "need_arrange": True, "objects": objects})
    asm_path = os.path.join(tmp, fname + ".json")
    with open(asm_path, "w") as f:
        json.dump(asm, f)
    fil = ";".join([filament_preset(i, c, tmp) for i, c in enumerate(colours)])
    cmd = [BAMBU, "--load-settings",
           os.path.join(PROFILES, "machine", "Bambu Lab %s 0.4 nozzle.json" % MODEL) + ";" +
           os.path.join(PROFILES, "process", "0.20mm Standard @BBL %s.json" % MODEL),
           "--load-filaments", fil, "--load-assemble-list", asm_path,
           "--export-3mf", fname + ".3mf", "--outputdir", tmp]
    subprocess.run(cmd, check=True, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, timeout=300)
    raw = os.path.join(tmp, fname + ".3mf")
    final = os.path.join(out, fname + ".3mf")
    pictures = finish(raw, final, colours)
    return final, pictures


def meshes(z):
    """Mesh of every object id of every model file in the 3MF: id -> (vertices, triangles)."""
    ns = {"m": "http://schemas.microsoft.com/3dmanufacturing/core/2015/02"}
    out = {}
    for name in z.namelist():
        if not name.endswith(".model"):
            continue
        root = ET.fromstring(z.read(name))
        for obj in root.iter("{%s}object" % ns["m"]):
            mesh = obj.find("m:mesh", ns)
            if mesh is None:
                continue
            v = np.array([[float(e.get(k)) for k in "xyz"] for e in mesh.find("m:vertices", ns)])
            t = np.array([[int(e.get(k)) for k in ("v1", "v2", "v3")] for e in mesh.find("m:triangles", ns)])
            out[(name, obj.get("id"))] = (v, t)
    return out


def matrix(s):
    if not s:
        return np.eye(4)
    a = [float(x) for x in s.split()]
    m = np.eye(4)
    m[:3, :3] = np.array(a[:9]).reshape(3, 3).T
    m[:3, 3] = a[9:12]
    return m


def finish(raw, final, colours):
    """Sets the filament colours, draws the plate pictures, writes the final 3MF."""
    z = zipfile.ZipFile(raw)
    ns = "{http://schemas.microsoft.com/3dmanufacturing/core/2015/02}"
    pns = "{http://schemas.microsoft.com/3dmanufacturing/production/2015/06}"
    allm = meshes(z)
    main = ET.fromstring(z.read("3D/3dmodel.model"))
    objects = {o.get("id"): o for o in main.iter(ns + "object")}
    settings = ET.fromstring(z.read("Metadata/model_settings.config"))
    part_fil, obj_fil = {}, {}
    for o in settings.findall("object"):
        of = next((int(m.get("value")) for m in o.findall("metadata") if m.get("key") == "extruder"), 1)
        obj_fil[o.get("id")] = of
        for p in o.findall("part"):
            pf = next((int(m.get("value")) for m in p.findall("metadata") if m.get("key") == "extruder"), of)
            part_fil[(o.get("id"), p.get("id"))] = pf
    items = {i.get("objectid"): matrix(i.get("transform")) for i in main.iter(ns + "item")}
    pictures = {}
    for plate in settings.findall("plate"):
        pid = next(m.get("value") for m in plate.findall("metadata") if m.get("key") == "plater_id")
        parts = []
        for inst in plate.findall("model_instance"):
            oid = next(m.get("value") for m in inst.findall("metadata") if m.get("key") == "object_id")
            obj = objects[oid]
            top = items.get(oid, np.eye(4))
            for comp in obj.iter(ns + "component"):
                path = comp.get(pns + "path", "/3D/3dmodel.model").lstrip("/")
                v, t = allm[(path, comp.get("objectid"))]
                m = top @ matrix(comp.get("transform"))
                vv = (m[:3, :3] @ v.T).T + m[:3, 3]
                fil = part_fil.get((oid, comp.get("objectid")), obj_fil.get(oid, 1))
                parts.append((vv, t, colours[(fil - 1) % len(colours)]))
        img = Image.fromarray(render(parts, 512))
        b = io.BytesIO()
        img.save(b, "PNG")
        pictures[int(pid)] = b.getvalue()
    out = zipfile.ZipFile(final, "w", zipfile.ZIP_DEFLATED)
    for n in z.namelist():
        data = z.read(n)
        if n == "Metadata/project_settings.config":
            s = json.loads(data)
            s = fill_filaments(s)
            # As the Bambu Studio window writes them for a printer with one AMS (the command line leaves
            # them empty, and slicing for H2D then fails).
            s["extruder_ams_count"] = ["1#0|4#0"]
            s["curr_bed_type"] = "Textured PEI Plate"
            s["extruder_nozzle_stats"] = ["Standard#1"]
            s["filament_colour"] = colours
            data = json.dumps(s, indent=4).encode()
        m = re.match(r"Metadata/plate_(?:no_light_)?(\d+)\.png$", n)
        if m and int(m.group(1)) in pictures:
            data = pictures[int(m.group(1))]
        m = re.match(r"Metadata/plate_(\d+)_small\.png$", n)
        if m and int(m.group(1)) in pictures:
            small = io.BytesIO()
            Image.open(io.BytesIO(pictures[int(m.group(1))])).resize((128, 128), Image.LANCZOS).save(small, "PNG")
            data = small.getvalue()
        out.writestr(n, data)
    out.close()
    return pictures


def main():
    models, out = sys.argv[1], sys.argv[2]
    os.makedirs(out, exist_ok=True)
    index = []
    for product, variant, fname, colours, plates in PROJECTS:
        path, pictures = build(os.path.abspath(models), os.path.abspath(out), product, variant, fname, colours, plates)
        pic = os.path.join(out, fname + ".png")
        with open(pic, "wb") as f:
            f.write(pictures[min(pictures)])
        index.append({"product": product, "variant": variant, "file": path, "preview": pic})
        print("made", path)
    with open(os.path.join(out, "projects.json"), "w") as f:
        json.dump(index, f, indent=1)


if __name__ == "__main__":
    main()
