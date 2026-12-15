#!/usr/bin/env python3
"""Fills a fresh demo farm (simulated printers) with the demo projects and queue tasks.

    python site/demo/fill.py <projects dir> [farm url, default http://127.0.0.1:8090]
"""
import json
import os
import sys
import urllib.request
import uuid

URL = sys.argv[2] if len(sys.argv) > 2 else "http://127.0.0.1:8090"

CATEGORY = {"Hex Planter": "Home", "Hex Coaster": "Home", "Cable Clip": "Desk", "Phone Stand": "Desk",
            "Gear Kit": "Toys"}
NOTES = {"Hex Planter": "Hexagonal planter with a drain hole, three sizes.",
         "Hex Coaster": "Coaster with a raised honeycomb, two colours.",
         "Cable Clip": "Clip for desk cables, sold in packs of 24.",
         "Phone Stand": "Folding-angle phone stand.",
         "Gear Kit": "Toy gear set: two big and seven small gears."}
TAGS = {"Hex Planter": ["garden"], "Hex Coaster": ["kitchen", "gift"], "Cable Clip": ["office"],
        "Phone Stand": ["office", "gift"], "Gear Kit": ["kids"]}
# variant -> queue task (sets = how many times every plate is printed, colour rule)
QUEUE = {
    # Printed in the weeks before the screenshots (history for the reports).
    ("Hex Planter", "S 70mm"): {"sets": 14, "colors": "manual", "name": "Planters S, November orders"},
    ("Cable Clip", "5mm"): {"sets": 16, "colors": "one", "name": "Clips 5mm, shop stock"},
    ("Hex Planter", "L 120mm"): {"sets": 6, "colors": "manual", "name": "Planters L for a garden shop"},
    # The queue on the screenshots.
    ("Gear Kit", "Classic"): {"sets": 6, "colors": "same", "name": "Gear kits for the school fair"},
    ("Hex Coaster", "Set of 4"): {"sets": 8, "colors": "file", "name": "Coasters, shop stock"},
    ("Cable Clip", "8mm"): {"sets": 10, "colors": "one", "name": "Clips 8mm, any colour"},
    ("Hex Planter", "M 90mm"): {"sets": 6, "colors": "manual", "name": "Planters M for the market"},
    ("Phone Stand", "Standard"): {"sets": 4, "colors": "manual", "name": ""},
}


def call(method, path, body=None, ctype="application/json"):
    data = body if isinstance(body, (bytes, type(None))) else json.dumps(body).encode()
    req = urllib.request.Request(URL + path, data=data, method=method, headers={"Content-Type": ctype})
    with urllib.request.urlopen(req, timeout=600) as r:
        return json.loads(r.read() or b"null")


def multipart(parts):
    b = uuid.uuid4().hex
    out = b""
    for name, filename, data in parts:
        out += ("--%s\r\nContent-Disposition: form-data; name=\"%s\"" % (b, name)).encode()
        if filename:
            out += ("; filename=\"%s\"" % filename).encode()
        out += b"\r\n\r\n" + data + b"\r\n"
    out += ("--%s--\r\n" % b).encode()
    return out, "multipart/form-data; boundary=" + b


PURCHASES = [
    {"bought_on": "2026-11-18", "shop": "Filament shop", "currency": "EUR", "price": 456, "items": [
        {"kind": "filament", "brand": "Bambu Lab", "product": "PLA Basic", "material": "PLA", "color": "#F2F0EB",
         "color_name": "Jade White", "qty": 18, "unit_g": 1000, "price": 342},
        {"kind": "filament", "brand": "Bambu Lab", "product": "PLA Basic", "material": "PLA", "color": "#161616",
         "color_name": "Black", "qty": 6, "unit_g": 1000, "price": 114}]},
    {"bought_on": "2026-11-26", "shop": "Filament shop", "currency": "EUR", "price": 339, "items": [
        {"kind": "filament", "brand": "Bambu Lab", "product": "PLA Matte", "material": "PLA", "color": "#1E88E5",
         "color_name": "Marine Blue", "qty": 3, "unit_g": 1000, "price": 57},
        {"kind": "filament", "brand": "Bambu Lab", "product": "PLA Basic", "material": "PLA", "color": "#E53935",
         "color_name": "Red", "qty": 3, "unit_g": 1000, "price": 54},
        {"kind": "filament", "brand": "Bambu Lab", "product": "PLA Basic", "material": "PLA", "color": "#43A047",
         "color_name": "Bambu Green", "qty": 12, "unit_g": 1000, "price": 228}]},
    {"bought_on": "2026-12-04", "shop": "Local reseller", "currency": "EUR", "price": 79, "items": [
        {"kind": "filament", "brand": "Generic", "product": "PLA", "material": "PLA", "color": "#FF7A00",
         "color_name": "Orange", "qty": 2, "unit_g": 1000, "price": 30},
        {"kind": "nozzle", "brand": "Bambu Lab", "product": "Hardened steel nozzle", "size": "0.4", "qty": 2,
         "price": 35, "printer_model": "Bambu Lab H2D"},
        {"kind": "plate", "brand": "Bambu Lab", "product": "Textured PEI plate", "size": "350x320", "qty": 1,
         "price": 14}]},
]


def main():
    projects = sys.argv[1]
    for p in PURCHASES:
        call("POST", "/api/manage/purchases", p)
    for pr in call("GET", "/api/printers"):
        call("PUT", "/api/printers/%s/plate" % pr["id"], {"plate": "textured_pei"})
    call("PUT", "/api/slicers", {"models": [{"model": m, "slicer": "bambu"} for m in
                                            ("Bambu Lab A2L", "Bambu Lab H2D", "Bambu Lab H2S")]})
    with open(os.path.join(projects, "projects.json")) as f:
        index = json.load(f)
    for p in index:
        q = QUEUE.get((p["product"], p["variant"]))
        meta = {"source": "demo", "category": CATEGORY[p["product"]], "product": p["product"],
                "variant": p["variant"], "notes": NOTES[p["product"]], "tags": TAGS[p["product"]],
                "queue": q}
        with open(p["file"], "rb") as f:
            file_data = f.read()
        with open(p["preview"], "rb") as f:
            pic = f.read()
        body, ctype = multipart([("meta", None, json.dumps(meta).encode()),
                                 ("file", os.path.basename(p["file"]), file_data),
                                 ("preview", os.path.basename(p["preview"]), pic)])
        res = call("POST", "/api/intake", body, ctype)
        print(p["product"], p["variant"], "->", res["project"]["code"],
              [(x["model"], x["how"]) for x in res["printers"]], "task" if res.get("task") else "", res.get("warnings"))


if __name__ == "__main__":
    main()
