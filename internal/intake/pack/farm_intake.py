"""Client for the Farmchestra intake API: send slicer projects (3MF) to the print farm.

Standard library only (Python 3.8+). Copy this file into the sending program.

    from farm_intake import FarmClient, FarmError

    farm = FarmClient("http://farmchestra.local")   # or "http://192.168.1.10:8080"
    try:
        res = farm.send("out/monolith_220.3mf", product="Monolith", variant="220x25mm",
                        category="Slump Mold", params={"size": 220}, preview="out/monolith.png",
                        queue={"sets": 1})
        # res["printers"]: every farm printer model, "own" / "switched" / "no" (+ why)
    except FarmError as e:
        if e.code == "exists":       # the variant already has a slicer project
            ...                      # ask the person, then send again with replace=True
                                     # (a one-off order: replace=<its code "P0153">)
        else:
            print(e)                 # e.message is meant for a person

Command line:
    python farm_intake.py info --url http://farmchestra.local
    python farm_intake.py send monolith_220.3mf --product Monolith --variant 220x25mm \
        --category "Slump Mold" --params params.json --preview shot.png --queue 1
"""

import json
import mimetypes
import os
import sys
import urllib.error
import urllib.request
import uuid

API_VERSION = 2  # the farm's /api/intake api_version this client was written for


class FarmError(Exception):
    """The farm refused the request or could not be reached.

    code: "bad_request" (fix the request), "bad_file" (fix the file), "exists" (the variant
    already has a slicer project: ask, then send with replace=True),
    "server" (a fault in the farm), "unreachable" (no answer: the farm is off or the
    address is wrong). message is a sentence for a person. existing lists the files that
    are already there (code "exists"): [{"model": ..., "file": ...}].
    """

    def __init__(self, code, message, status=0, existing=None):
        super().__init__(message)
        self.code = code
        self.message = message
        self.status = status
        self.existing = existing or []


class FarmClient:
    def __init__(self, url="http://farmchestra.local", timeout=300):
        self.url = url.rstrip("/")
        self.timeout = timeout

    def info(self):
        """What the farm has: {"api_version", "printer_models", "categories", "products":
        [{"id", "code", "name", "category", "variants", "models"}]}."""
        return self._request("GET", "/api/intake")

    def send(self, files, product, variant="", category="", one_off=False, replace=False,
             params=None, preview=None, queue=None, notes="", tags=None, source="", lock_model=None,
             parent="", order=""):
        """Sends the slicer project of one variant of a product.

        files:    path of ONE .3mf slicer project (not sliced, printer set), made for any farm
                  printer model: the farm switches it to its other models (a list of one is
                  accepted too)
        product:  product name; an existing product of that name gets the files (case, spaces,
                  "_" and "-" ignored), otherwise a new product is created
        variant:  variant name (a size, a font...); "" = the product's main variant
        category: display name; used when the product is created (created when missing)
        one_off:  a single order: kept apart from the catalog, deleted by the farm after printing.
                  Every one-off send is a NEW order (names are not looked up), unless order
                  names an order the farm has or replace is the order's code
        order:    one-off only: the shop's order number ("#1234"); a send with the number of
                  an order the farm has goes to that order, else a new order gets it
        parent:   one-off only: the catalog product the order is made for ("" = the product of
                  the same name); the product's page sums up its orders
        replace:  True = put the project in place of the variant's project (any printer
                  model); a product code ("P0153") = send into that very product or one-off
                  order and replace its variant's project
        params:   dict of the settings the variant was made with (kept with the variant)
        preview:  path of a picture (PNG/JPEG) shown for the variant until a real photo is added
        queue:    None, a number of sets, or {"sets", "colors": "file"|"manual"|"same"|"one", "name", "notes",
                  "night": True|False (long plates in the farm's night window)}:
                  also add a print task for the whole variant to the queue
        lock_model: True = print only on the printer model of the project (never switched);
                  False = on every farm model it fits; None = leave the variant's setting
        Returns the farm's answer (see REFERENCE.md); raises FarmError.
        """
        if isinstance(files, (str, os.PathLike)):
            files = [files]
        files = list(files)
        if len(files) != 1:
            raise FarmError("bad_request", "Send ONE slicer project per variant (%d given): "
                            "the farm switches it to its other printer models." % len(files))
        if isinstance(queue, int):
            queue = {"sets": queue}
        meta = {"source": source or "unknown", "category": category, "product": product,
                "variant": variant, "one_off": bool(one_off),
                "replace": replace.strip() if isinstance(replace, str) else bool(replace),
                "notes": notes, "tags": list(tags or [])}
        if lock_model is not None:
            meta["lock_model"] = bool(lock_model)
        if parent:
            meta["parent"] = parent
        if order:
            meta["order"] = order
        if params is not None:
            meta["params"] = params
        if queue is not None:
            meta["queue"] = queue
        parts = [("meta", None, json.dumps(meta).encode("utf-8"), "application/json")]
        for f in files:
            parts.append(("file", os.path.basename(f), _read(f), "application/octet-stream"))
        if preview:
            kind = mimetypes.guess_type(str(preview))[0] or "application/octet-stream"
            parts.append(("preview", os.path.basename(preview), _read(preview), kind))
        body, ctype = _multipart(parts)
        return self._request("POST", "/api/intake", body, ctype)

    def _request(self, method, path, body=None, ctype=None):
        req = urllib.request.Request(self.url + path, data=body, method=method)
        if ctype:
            req.add_header("Content-Type", ctype)
        try:
            with urllib.request.urlopen(req, timeout=self.timeout) as r:
                return json.loads(r.read().decode("utf-8"))
        except urllib.error.HTTPError as e:
            raw = e.read().decode("utf-8", "replace")
            try:
                doc = json.loads(raw)
            except ValueError:
                doc = {"error": raw.strip() or e.reason}
            code = doc.get("code") or ("server" if e.code >= 500 else "bad_request")
            raise FarmError(code, doc.get("error", str(e)), e.code, doc.get("existing")) from None
        except (urllib.error.URLError, OSError) as e:
            reason = getattr(e, "reason", e)
            raise FarmError("unreachable", "The farm at %s does not answer: %s" % (self.url, reason)) from None


def fix_wipe_tower(path, tower_issues, out_path=None):
    """Applies the farm's wipe tower fixes to a 3MF slicer project.

    tower_issues: res["files"][0]["tower_issues"] from send() (or [] = nothing to do). Each issue
    moves the tower of its plate to fix_x/fix_y, or (disable) turns the prime tower off.
    Writes out_path (default: the same file). Returns True when the file was changed: then save
    it and send it again with replace=True. Better still: place the tower in the generator
    itself (see SKILL.md, wipe tower) so the farm never has to say it.
    """
    import zipfile
    if not tower_issues:
        return False
    out_path = out_path or path
    with zipfile.ZipFile(path) as src:
        items = [(i, src.read(i.filename)) for i in src.infolist()]
    changed = False
    for n, (info, data) in enumerate(items):
        if info.filename != "Metadata/project_settings.config":
            continue
        cfg = json.loads(data.decode("utf-8"))
        for issue in tower_issues:
            if issue.get("disable"):
                cfg["enable_prime_tower"] = "0"
                # Listed as a change of the process preset, so it is kept when the farm
                # switches the project to its other printer models.
                diff = cfg.get("different_settings_to_system")
                if isinstance(diff, list) and diff:
                    keys = [k for k in str(diff[0]).split(";") if k]
                    if "enable_prime_tower" not in keys:
                        keys.append("enable_prime_tower")
                    diff[0] = ";".join(sorted(keys))
                changed = True
                continue
            plate = int(issue.get("plate", 1)) - 1
            for key, val in (("wipe_tower_x", issue["fix_x"]), ("wipe_tower_y", issue["fix_y"])):
                lst = cfg.get(key)
                if not isinstance(lst, list) or not lst:
                    continue
                at = plate if plate < len(lst) else len(lst) - 1
                lst[at] = "%.3f" % float(val)
                changed = True
        items[n] = (info, json.dumps(cfg, indent=4).encode("utf-8"))
    if not changed:
        return False
    tmp = out_path + ".tmp"
    with zipfile.ZipFile(tmp, "w", zipfile.ZIP_DEFLATED) as dst:
        for info, data in items:
            dst.writestr(info, data)
    os.replace(tmp, out_path)
    return True


def _read(path):
    with open(path, "rb") as f:
        return f.read()


def _multipart(parts):
    boundary = "farm-" + uuid.uuid4().hex
    out = []
    for name, filename, data, kind in parts:
        head = 'Content-Disposition: form-data; name="%s"' % name
        if filename is not None:
            safe = filename.replace('"', "_").replace("\r", "_").replace("\n", "_")
            head += '; filename="%s"' % safe
        out.append(("--%s\r\n%s\r\nContent-Type: %s\r\n\r\n" % (boundary, head, kind)).encode("utf-8"))
        out.append(data)
        out.append(b"\r\n")
    out.append(("--%s--\r\n" % boundary).encode("ascii"))
    return b"".join(out), "multipart/form-data; boundary=" + boundary


def _main(argv):
    import argparse

    ap = argparse.ArgumentParser(description="Send slicer projects to Farmchestra")
    ap.add_argument("--url", default="http://farmchestra.local")
    # --url is accepted before or after the command; after it, it wins.
    url_opt = argparse.ArgumentParser(add_help=False)
    url_opt.add_argument("--url", default=argparse.SUPPRESS)
    sub = ap.add_subparsers(dest="cmd", required=True)
    sub.add_parser("info", parents=[url_opt])
    s = sub.add_parser("send", parents=[url_opt])
    s.add_argument("file")
    s.add_argument("--product", required=True)
    s.add_argument("--variant", default="")
    s.add_argument("--category", default="")
    s.add_argument("--one-off", action="store_true")
    s.add_argument("--parent", default="", help="one-off: the catalog product the order is for")
    s.add_argument("--order", default="", help="one-off: the shop's order number")
    s.add_argument("--replace", nargs="?", const=True, default=False, metavar="CODE",
                   help="replace the variant's project; with a code (P0153): of that product/order")
    s.add_argument("--params", help="JSON file with the generation parameters")
    s.add_argument("--preview", help="picture of the variant")
    s.add_argument("--queue", type=int, metavar="SETS", help="add a print task with this many sets")
    s.add_argument("--colors", choices=["file", "manual", "same", "one"], default="file")
    s.add_argument("--source", default="farm_intake.py")
    s.add_argument("--lock-model", action="store_true", help="print only on the project's printer model")
    a = ap.parse_args(argv)
    farm = FarmClient(a.url)
    try:
        if a.cmd == "info":
            res = farm.info()
        else:
            params = None
            if a.params:
                with open(a.params, encoding="utf-8") as f:
                    params = json.load(f)
            queue = {"sets": a.queue, "colors": a.colors} if a.queue else None
            res = farm.send(a.file, a.product, a.variant, a.category, a.one_off, a.replace,
                            params, a.preview, queue, source=a.source,
                            lock_model=True if a.lock_model else None, parent=a.parent,
                            order=a.order)
    except FarmError as e:
        print("error [%s]: %s" % (e.code, e.message), file=sys.stderr)
        for x in e.existing:
            print("  already there: %s (%s)" % (x.get("file"), x.get("model")), file=sys.stderr)
        return 1
    print(json.dumps(res, indent=2))
    return 0


if __name__ == "__main__":
    sys.exit(_main(sys.argv[1:]))
