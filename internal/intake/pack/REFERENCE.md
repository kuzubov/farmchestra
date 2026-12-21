# Farmchestra intake API - reference

API version 2 (2026-12: one slicer project per variant, the farm switches it to its other
printer models; version 1 took one file per printer model). Base address: the farm server, e.g. `http://farmchestra.local` (port 80) or
`http://<ip>:8080`. No authentication (local network only). All answers are JSON.

## GET /api/intake

What the farm has. Catalog products only (one-off products are not listed).

```json
{
  "api_version": 2,
  "printer_models": ["Bambu Lab A2L", "Bambu Lab H2D", "Bambu Lab H2S", "Creality K2 Plus"],
  "categories": ["Slump Mold", "Stamp"],
  "products": [
    {"id": 7, "code": "P0007", "name": "Monolith", "category": "Slump Mold",
     "variants": ["220x25mm"], "models": ["Bambu Lab H2D", "Bambu Lab H2S"]}
  ]
}
```

`variants` lists variants that have slicer projects; `models` the printer models their projects
are made for (the farm prints them on its other models too, when they fit). `printer_models` are
the models of the printers on the farm (online or not).

## POST /api/intake

`multipart/form-data` with these parts (any order):

| part | count | content |
|---|---|---|
| `meta` | 1 | JSON, below (a plain form field, no file name needed) |
| `file` | exactly 1 | slicer project `.3mf` with a file name, made for any farm printer model |
| `preview` | 0 or 1 | picture (`.png`, `.jpg`) with a file name |

### meta

```json
{
  "source": "shop_generators",
  "category": "Slump Mold",
  "product": "Monolith",
  "variant": "220x25mm",
  "one_off": false,
  "parent": "",
  "order": "",
  "replace": false,
  "lock_model": false,
  "notes": "",
  "tags": ["plates"],
  "params": {"size": 220, "depth": 25},
  "queue": {"sets": 1, "colors": "file", "name": "", "notes": "", "night": false}
}
```

| field | type | meaning |
|---|---|---|
| `source` | string | the sending program (logged, kept with `params`) |
| `category` | string | category display name; the product is looked for in it and created in it; found ignoring case, created when missing; "" = no category (the product of that name in any category) |
| `product` | string, required | product name; a catalog product is matched ignoring case, spaces, `_`, `-` among catalog products and, when `category` is given, of that category (or of none); created when not found; up to 120 characters. A one-off order is never matched by name: see `order` |
| `variant` | string | variant name; "" = main variant; becomes a folder name (ASCII letters, digits, spaces, `_ - .`; Cyrillic is transliterated; up to 80) |
| `one_off` | bool | single order: hidden from the catalog, deleted N days (farm setting, default 14) after its tasks are done. Every one-off send creates a new order, unless `order` names an order the farm has or `replace` is its code |
| `order` | string | one-off only (`bad_request` otherwise): the shop's order number (up to 60 characters, spaces folded, case ignored). A send with the number of an order the farm has (not deleted) goes to that order; otherwise a new order is created with this number. Shown with the order on the farm |
| `parent` | string | one-off only: the catalog product the order is made for (matched like `product`, in `category`); "" = the catalog product of the same name, if any. Linked orders are summed up on the product's page. An unknown name gives a warning (the order is stored, not linked) |
| `replace` | bool or string | true: put the project in place of the variant's project (whatever printer model it was for). Without it a variant that has a project gives 409 `exists`. A product code (`"P0153"`, case ignored) instead of true: send into that very product or one-off order (the name sent is not looked up) and replace its variant's project; an unknown code, or a one-off code without `one_off` (and the other way round), is `bad_request`. On a one-off send without `order` or a code, true is ignored with a warning (the order is new) |
| `lock_model` | bool or left out | true: the variant prints only on the printer model of its project, never switched to another model; false: on every model it fits; left out: unchanged (a new variant: false) |
| `notes` | string | product notes, used only when the product is created |
| `tags` | string[] | added to the product's tags |
| `params` | any JSON | settings the variant was made with; stored as `generator_params.json` in the variant (`{"source", "sent_at", "params"}`), replaced by the next send that has params |
| `queue` | object or null | add a print task for the variant: `sets` (1-10000, default 1) = how many times every plate is printed; `colors` `"file"` (default, colours of the 3MF), `"manual"` (a person maps colours to loaded filament at start) `"same"` (as `"manual"`, then the colours of the first start are required for every other plate of the task) or `"one"` (every colour of the 3MF prints from one spool of the material, any colour; the farm slices the plate in one colour); `name`, `notes` of the task; `night` true: the queue proposes the task's long plates to start in the farm's night window (setting) and the short ones in the day |

Unknown meta fields are refused (`bad_request`), so typos are caught.

### Files

The `file` must be a slicer project 3MF from Bambu Studio or OrcaSlicer with a printer preset:
- not G-code, not a sliced `.gcode.3mf` / plate export (`bad_file`),
- not geometry only (a 3MF from a CAD program, no printer settings) (`bad_file`),
- with a printer model set (`bad_file` otherwise),
- exactly one file in a request (`bad_request` for two or more).

How the farm prints one project on every printer model: when it slices for another model it
switches the project to that printer with OrcaSlicer's presets (printer preset of that model with
the same nozzle size; process of the same name, else the standard one of the same layer height;
each filament of the same name, else `Generic <type>`), keeps the settings changed over the
presets (`different_settings_to_system` in the 3MF), and keeps every plate's layout, centred on
the other bed. A model is not used for the variant when a plate does not fit its bed
(`does_not_fit`), the farm has no presets for it (`no_presets`, `no_process`, `no_filament`), the
project uses two nozzle sizes (`nozzles`), or `lock_model` is set (`locked`).

All files are checked before anything is created: a refused request changes nothing.
The file is stored under its own name in `slicer/<variant>/` of the product folder.

### Success: 200

```json
{
  "project": {"id": 7, "code": "P0007", "name": "Monolith", "one_off": false, "created": false,
              "url": "#/projects/7"},
  "category": {"id": 2, "name": "Slump Mold", "created": false},
  "variant": {"name": "220x25mm", "created": true, "lock_model": false},
  "files": [{"name": "monolith_220.3mf", "path": "slicer/220x25mm/monolith_220.3mf",
             "model": "Bambu Lab H2S", "plates": 2, "replaced": false}],
  "printers": [
    {"model": "Bambu Lab H2S", "how": "own"},
    {"model": "Bambu Lab H2D", "how": "switched", "process": "0.20mm Standard @BBL H2D"},
    {"model": "Bambu Lab A2L", "how": "no", "problem": "does_not_fit",
     "text": "Plate 2 does not fit on Bambu Lab A2L (bed 330 x 320 mm, the plate needs 335 x 200 x 25 mm)."},
    {"model": "Creality K2 Plus", "how": "switched", "process": "0.20mm Standard @Creality K2 Plus 0.4 nozzle"}
  ],
  "task": {"id": 12, "sets": 1, "url": "#/queue"},
  "warnings": ["Bambu Lab A2L: Plate 2 does not fit on Bambu Lab A2L (bed 330 x 320 mm, the plate needs 335 x 200 x 25 mm)."]
}
```

- `category` is null when the product has none.
- `project.parent` (one-off orders only, when linked): `{"id", "code", "name"}` of the catalog
  product the order belongs to. `project.order`: the shop order number of a one-off order, when it
  has one.
- `task` is null when `queue` was not sent or the task could not be added (then a warning says why;
  the files are stored).
- `url` values are paths of the farm UI: open `<base>/<url>`, e.g. `http://farmchestra.local/#/projects/7`.
- `printers`: every printer model of the farm. `how`: `own` (the project is made for it; `no`
  with `does_not_fit` when a plate stands outside the bed of its own printer),
  `switched` (the farm switches it; `process` is the process preset used, `process_from` the
  project's own when that printer has no preset of the same name), `no` (`problem` code, `text`
  for a person: `does_not_fit`, `no_presets`, `no_process`, `no_filament`, `nozzles`, `locked`).
  Background slicing for every model follows; the farm UI shows the times.
- `files[].tower_issues` (only when there are any): plates whose wipe tower (its estimated size,
  without its own brim) stands on the outline of the parts with their brim, or less than 3 mm
  from it - the farm's slicer refuses such a file. Each:
  `{"plate": 1, "problem": "too_close" | "overlap", "gap_mm": 4, "fix_x": 264, "fix_y": 254,
  "disable": false, "text": "..."}`: move the plate's tower (`wipe_tower_x`/`wipe_tower_y`) to
  `fix_x`/`fix_y`, or with `disable: true` (no room on the bed) set `enable_prime_tower` to `"0"`
  and add `enable_prime_tower` to the first entry of `different_settings_to_system`.
  `farm_intake.fix_wipe_tower(path, issues)` does it; then send again with `replace=true`.
  The file is stored anyway, and each issue is also in `warnings`.
- `warnings`: sentences for a person, e.g. the printer models the variant cannot print on (not
  for `locked`), a preview or params that could not be saved, a task that could not be added.

### Errors

Body: `{"code": "...", "error": "sentence for a person", "existing": [...]}`.

| HTTP | code | meaning | what to do |
|---|---|---|---|
| 400 | `bad_request` | meta missing or wrong | fix the request |
| 400 | `bad_file` | a file cannot be used | fix the file (see Files) |
| 400 | `bad_request` | two or more files | send one project per variant |
| 409 | `exists` | the variant has a slicer project already (any printer model) | ask the person; send again with `replace: true` (or the product code) |
| 500 | `server` | fault in the farm | report it |
| 503 | - | the farm is starting or the catalog is off | try later |

`existing` (code `exists`): `[{"model": "Bambu Lab H2S", "file": "slicer/220x25mm/old.3mf"}]`.

## Examples (curl)

```sh
curl http://farmchestra.local/api/intake

curl -F 'meta={"source":"curl","category":"Slump Mold","product":"Monolith","variant":"220x25mm","queue":{"sets":1}};type=application/json' \
     -F file=@monolith_220.3mf -F preview=@monolith.png \
     http://farmchestra.local/api/intake
```

## GET /api/intake/settings, PUT /api/intake/settings

`{"keep_days": 14, "api_version": 2}` - days a one-off product is kept after its tasks are done
(PUT `{"keep_days": n}`, 1-365). Normally changed by a person in the farm's Settings.

## GET /api/intake/pack.zip

This knowledge pack (SKILL.md, REFERENCE.md, farm_intake.py) as a zip.
