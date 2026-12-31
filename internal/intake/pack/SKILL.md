---
name: farm-intake
description: Send slicer projects (3MF) from this program to the Farmchestra print farm - create a catalog product, add a variant to an existing product, send a one-off order, and optionally put a print task into the farm's queue. Use when building or changing a "Send to farm" feature, or when asked to send files to the farm.
---

# Sending to Farmchestra

Farmchestra is a separate program (a Go server on the local network, `http://farmchestra.local`
or `http://<ip>:8080`) that runs a farm of 3D printers (Bambu Lab H2D/H2S/A2L, Creality K2 Plus).
It keeps a catalog of products and a print queue; a person starts every print from the queue.
This program does NOT print and does NOT talk to printers: it sends slicer projects to the farm
with one HTTP call, and the farm files them. The two programs stay separate; the only link is
the HTTP API described here (full details: `REFERENCE.md`, ready client: `farm_intake.py`).

## The farm's model (what you send into)

- **Category** (a shop section, e.g. "Slump Mold", "Stamp") -> **Product** (e.g. "Monolith")
  -> **Variant** (e.g. "220x25mm": a size, a font...) -> **ONE slicer project (3MF)**, made for
  any printer model of the farm (API version 2).
- **The farm switches the project to its other printer models itself** when it slices: the
  printer, process and filament presets of the other printer (OrcaSlicer's, same names or the
  nearest), the settings the person changed over the presets kept, every plate's layout kept
  (centred on the other bed). So the queue prints "plate 3 of Monolith 220x25mm" on any free
  printer that it fits. Do NOT make one file per printer any more.
- A model where a plate does **not fit the bed** (or that the farm has no presets for) is simply
  not used for that variant; the answer of a send lists every farm printer model and why. Nest the
  plates for the **smallest bed** you want the variant printed on (A2L 330x320 mm, H2S 340x320,
  H2D 350x320, K2 Plus 350x350).
- `lock_model: true` keeps a variant on the printer model of its project only (never switched),
  for work that must print on that printer.
- Check the size yourself before sending: every object must stand fully inside the bed of the
  project's printer (a 340 x 340 mm part does not fit a 340 x 320 mm bed). The farm answers such a
  project with `how: "no"`, `does_not_fit` even for its own model, and it cannot be printed.
- The farm keeps **slicer projects, never G-code**: it slices the 3MF itself when a print is
  started (fresh every time). Send the Bambu Studio / OrcaSlicer project 3MF with printer,
  process and filament settings inside - NOT a sliced `.gcode.3mf`, NOT a geometry-only 3MF.
- A **one-off** product is a single order: it is kept apart from the catalog (its own tab) and the
  farm deletes it some days (setting, default 14) after its print tasks are done.
  **Every one-off send is a new order**, even when another order has the same name (customs
  often do): one order never takes another's place. Two ways to send into an order the farm
  already has: the shop's order number (`order`, e.g. `"#1234"`: a send with the number of an
  order the farm has goes to that order), or `replace` with the order's code (`"P0153"`, from
  `res["project"]["code"]` of the first send) to put a corrected file in its place.
  A one-off order made for a catalog product (a custom set of a product, a few pieces of it) is
  linked to that product: by default the catalog product of the same name in the category sent,
  or the one named by `parent`. The product's page then counts the order with it (sets printed
  of the product and of its orders), also after the order is deleted. `res["project"]["parent"]`
  (`code`, `name`) tells the link; no `parent` in the answer = not linked.

## What the farm does with a send

| You send | The farm |
|---|---|
| `one_off` without `order` | always creates a new order (the name is not looked up) |
| `one_off` with an `order` number the farm has (not deleted) | adds to that order (its variant that has a project: `exists`, see below) |
| `one_off` with an `order` number it does not have | creates a new order with that number |
| `replace` = a product code (`"P0153"`) | sends into that very product or order (the name sent is not looked up); a one-off code needs `one_off`, a catalog code needs it off |
| product name it does not know in `category` | creates the product (in `category`; the category is created when missing) |
| product name it knows in `category` (or a product of that name in no category) | adds to that product |
| product name it knows only in another category | creates a new product in `category`: the same name in two categories is two products (a cutter and a stamp of one design) |
| no `category` | adds to the product of that name in any category (the oldest when there are several), else creates it without a category |
| variant it does not have | creates the variant |
| 3MF for a variant that has no project yet | stores it, and tells for every farm printer model whether it prints there (`printers`) |
| 3MF for a variant that already has one (any printer model) | **refuses with code `exists`** (HTTP 409) unless `replace` is true; with `replace` the new project takes the old one's place |
| two or more 3MF files in one send | refused (`bad_request`): one project per variant |
| `lock_model` true / false | the variant prints only on its project's printer model / on every model it fits; left out = unchanged |
| `queue` | also adds a print task (all plates of the variant x `sets`) to the queue |
| `params` | keeps them with the variant (shown on the farm's product page) |
| `preview` picture | shown as the variant's picture until a person adds a real photo |

Product names are compared ignoring case, spaces, `_` and `-` ("monolith", "Mono-lith" and
"MONOLITH" are the same product). Catalog products are matched only against catalog products,
and only in the category sent; one-off orders are never matched by name (see above). Category names are
compared ignoring case.
Variant names become folder names: keep them short ASCII (`220x25mm`, `12mm_lower`).

## How to send (Python)

Copy `farm_intake.py` into the program (standard library only) and:

```python
from farm_intake import FarmClient, FarmError

farm = FarmClient(settings.farm_url)            # configurable, default "http://farmchestra.local"
try:
    res = farm.send(
        "out/monolith_220.3mf",                                    # ONE project, any farm printer
        product="Monolith", variant="220x25mm", category="Slump Mold",
        params={"size": 220, "depth": 25, "seed": 17},             # what it was made with
        preview="out/monolith_220.png",                            # a render of the model
        queue={"sets": 1, "colors": "file"},                       # or None: catalog only
        source="shop_generators",
    )
except FarmError as e:
    if e.code == "exists":
        # e.existing = [{"model": "Bambu Lab H2S", "file": "slicer/220x25mm/old.3mf"}]
        # Ask the person "Replace the farm's project?" and on yes call send(..., replace=True)
        # (for a one-off order: replace=<the order's code>, or the same order number).
        ...
    elif e.code == "unreachable":
        ...  # farm off or wrong address: the local file is still saved, say so
    else:
        ...  # show e.message to the person (it is written for people)
```

`res` (success) tells what happened - show a one-line summary to the person:
`res["project"]` (`code`, `name`, `created`, `one_off`, `order`, `url`), `res["category"]`
(`name`, `created`), `res["variant"]` (`name`, `created`), `res["files"]`
(`name`, `model`, `plates`, `replaced`, and `tower_issues` when the wipe tower is wrong, see
below), `res["printers"]` (every farm printer model: `model`,
`how` = `own` | `switched` | `no`, and for `no` the `problem` and `text`, e.g. `does_not_fit`),
`res["task"]` (null or `id`, `sets`), `res["warnings"]` (sentences; show them: they include the
models the variant cannot print on). The farm UI link is `farm_url + "/" + res["project"]["url"]`.

`farm.info()` returns the printer models on the farm, the categories and the catalog products
with their variants - use it to show what already exists or to warn before replacing.

## Rules and pitfalls

- **Save locally first, then send.** Sending is an extra step after the normal save; a failed
  send never loses the file. Never delete local files because they were sent.
- **One 3MF per variant.** Make it for one farm printer (the one the product is mostly printed
  on, or the smallest bed it must fit); the farm does the rest. Two files in one send are refused.
- **The printer model comes from the 3MF** (its printer preset), not from the file name. A 3MF
  without a printer model is refused. Use the farm's nozzle size (0.4 mm): the farm switches the
  printer, not the nozzle; a project with two nozzle sizes prints only on its own model.
- **Wipe (prime) tower: keep it off the parts and their brim (a few mm of room), inside the bed.**
  The farm slices on the command line, where Bambu Studio refuses a tower that runs into a part
  ("G-code conflicts detected ... move the wipe tower"). A generator that changes the part size
  must move the tower with it (`wipe_tower_x` / `wipe_tower_y` in
  `Metadata/project_settings.config`, the tower's front left corner, one value per plate). A rib
  tower (`wipe_tower_wall_type = rib`) grows with the print height: about 26 x 24 mm for 25 mm
  high parts, about 50 x 46 mm at 240 mm, never wider than `prime_tower_width`; its own brim (up to
  about 8 mm, may overlap the parts' brim) is not counted. The farm checks against the real
  outline of the parts (a round part leaves the bed corners free, a frame its opening). When the parts leave no
  room for it (e.g. a 300 mm part on a 340 x 320 bed), turn it off: `enable_prime_tower = "0"`, and
  add `enable_prime_tower` to the first entry of `different_settings_to_system` (the process
  changes, `;`-separated) - otherwise the farm's other printer models get the tower back
  (Bambu printers still purge into the chute at a colour change; the tower only makes the
  change cleaner). The farm checks every file it receives: a file with a bad tower is stored,
  but `res["files"][0]["tower_issues"]` lists each plate (`plate`, `problem` = `overlap` or
  `too_close`, `gap_mm`, the fix: `fix_x`/`fix_y` or `disable`, `text`) and `warnings` say it.
  Then fix the generator's placement, or call `fix_wipe_tower(path, issues)` from
  `farm_intake.py` and send the fixed file again with `replace=True` - and tell the person.
- **Use system presets (or presets based on them)** for printer, process and filaments, with a
  real `filament_type` and colour; changes made over them are kept on every printer.
- **Do not send with `replace` by default.** `exists` is how the farm protects a working project;
  replace only after the person confirmed it. Replace is for fixing a mistake in the same
  project. A new version of a catalog product (changed design) is a NEW product, so the farm's
  history keeps the old and the new apart - ask the person for the new name.
- **A one-off order is new on every send** unless it carries an `order` number the farm has or
  `replace` with its code. Keep the code from the answer if the generator may resend a fix.
- **Adding to the queue does not print.** It creates a task; a person starts it on a printer in
  the farm. `queue.colors`: `"file"` = print with the colours in the 3MF (default); `"manual"` =
  the person picks the loaded filament for each colour when starting (use for products where
  any colour is fine); `"same"` = like `"manual"`, but the colours picked at the first start are
  then required for every other plate of the task (use for products of many plates that must all
  match, e.g. a cutter set: any colours, but the same on every plate); `"one"` = every colour of
  the 3MF prints from one spool of the material, any colour (a two-colour design printed in one
  colour; the farm slices it without colour changes).
- Every send with `queue` adds a NEW task, even when the variant already has one.
- **Names are the link.** The farm stores no id of this program. If a person renames a product on
  the farm, the next send with the old name creates a new product.
- **No internet, no key.** The farm is on the local network only and needs no login. Make the
  address a setting (default `http://farmchestra.local`; `.local` names may not resolve on every PC -
  then use the IP, e.g. `http://192.168.1.10:8080`).
- Errors are JSON `{"code", "error"}`; `error` is a sentence for a person. HTTP 400 =
  `bad_request`/`bad_file`, 409 = `exists`, 5xx = farm fault.
- Large files are fine (no size limit); use a long timeout (the client uses 300 s).

## Slicers and colours (2026-12-19)

- **Which slicer prints it:** the farm slices for Bambu Lab printers (H2D, H2S, A2L) with Bambu
  Studio and for the Creality K2 Plus with OrcaSlicer, whatever program made the 3MF. A 3MF from
  either program works. A project made in OrcaSlicer opens in Bambu Studio only with warnings
  (newer or unknown settings), so for Bambu printers make it with Bambu Studio presets when a
  person may open it there.
- **Colour regions** (parts or modifier volumes with their own filament, e.g. a white face on a
  black stamp, a white marker under it) are fine: the farm prints them as the 3MF says.
- **Known Bambu Studio fault (02.09, single-nozzle printers H2S and A2L):** when a region of
  another filament reaches the top layer of an object, every layer of that region but the top
  one is printed with the object's own filament (a white face of two layers comes out with one,
  grey and with holes). The file is right; the H2D (two nozzles) and OrcaSlicer slice it right.
  The farm therefore slices every multi-colour project for Bambu printers with OrcaSlicer too,
  compares the filament of every layer, and prints the OrcaSlicer slice where they differ (the
  farm's product page says "colours fixed"). Nothing to change in the generator for it. A file
  opened in Bambu Studio and printed directly, not through the farm, shows the fault: check the
  top layers in its preview.

## Suggested UI in the sending program

Next to Save: a **Send to farm** button (or a "send after save" checkbox) with: product (name of
the generated product), variant (from the parameters), category (mapping from this program's
own categories to the farm's display names, kept in this program's settings), "one-off order"
checkbox, "add to queue" checkbox with a sets number, and the farm address in settings. After
sending, show the summary line ("Monolith / 220x25mm: new variant, prints on H2S, H2D, A2L
(K2 Plus: does not fit), task 12 in the queue") and the warnings; on `exists` ask before sending
again with replace. Optionally a checkbox "only on this printer model" (`lock_model`).

## Checking it works

`python farm_intake.py info --url http://farmchestra.local` lists what the farm has.
`python farm_intake.py send file.3mf --product "Test" --variant v1 --category Tests --url ...`
sends a file (delete the test product in the farm UI afterwards: Projects -> product -> Delete).
