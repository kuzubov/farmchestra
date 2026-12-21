# Changelog

All notable changes to Farmchestra. Versions follow [Semantic Versioning](https://semver.org/).

## [Unreleased]

- One-off orders are never matched by name any more: every one-off send through the intake API is a new
  order, even when another order has the same name (custom orders often do). A send goes into an order the
  farm has only by the shop's order number (new field `order`, shown with the order in the catalog, on the
  order's page, where it can be changed, in the queue and on the product page) or by `replace` with the
  order's code (`"P0153"`; `replace` now takes a product code as well as true).
- Long plates at night: a task can be marked "Long plates at night" (off by default; also `queue.night` in the
  intake API). The queue then proposes to each printer the longest plate left when it would start in the night
  window and the shortest one in the day. The window is set in Settings > Print queue (default 18:00-07:00).
- Nozzles page (Manager > Nozzles): the nozzles on all printers with their work and what is left to the limit,
  the ones taken off, and how long nozzles of each kind lasted.
- Plates and nozzles can name the purchase line they came from ("From purchase"): the day bought and the price
  per piece show on the plates and nozzles pages, and the purchase shows how many of the line are recorded.
- Wall monitor: an error hidden with "Hide" on the operator page is no longer shown on the monitor either.
- Work-by-hour report: a printer that the farm server never saw again after a restart is marked offline from
  the start (2 minutes after it); it was painted online until the next time it came back.

- New logo: program, shortcut, installer, tray and web page icons are drawn from one picture
  (`internal/logo/farmchestra.svg`, `go run ./build/icons` writes the icon files). The tray shows the
  server state as a coloured dot on the logo.
- The farm is announced on the network as `http://farmchestra.local` (was `farm.local`). Existing
  installs keep their `hostname` in `config.yaml`; set it to `farmchestra` to use the new name.
- Cost price report: "Cost of one copy" shows what one copy of a variant costs (one good print of every
  plate, failed prints shared in), with the cost of each plate and the whole copies made in the period.
- Intake API: a product is found by name within the category sent. The same name in another category is
  another product (a cutter and a stamp of one design were put into one product before).
- Colour check: a multi-colour project sliced by Bambu Studio is also sliced by OrcaSlicer and the filaments
  of every layer are compared. Where they differ, the OrcaSlicer print file is used and the project page says
  so. Bambu Studio 02.09 for single-nozzle printers (H2S, A2L) prints the layers of a part of another filament
  that reaches the top of an object with the object's own filament, all but the top layer.
- One-off orders linked to their product: a one-off order is linked to the catalog product of the same name in its
  category (or the one the sender names in the new intake field `parent`, or by hand on the order's page). The
  product page shows what was printed: whole sets and prints per variant, the linked orders (also deleted ones)
  and the totals.
- Wipe tower check: a rib tower saved by Bambu Studio 2.09 (`prime_tower_rib_wall`, no
  `wipe_tower_wall_type`) is now seen as a rib tower; it was taken for a plain tower of the full width.
- A stop of the farm server no longer hangs: background work that has not ended after 20 s is written to
  `logs/stop-stuck-<time>.txt` (what did not stop) and the server stops anyway.
- Prints that end while the farm server is off are closed as finished at their slicer time; the work-by-hour
  report no longer paints an open print over hours the printer was off.

## [1.0.0] - 2026-12-13

First public release.

- Bambu Lab printers over LAN (tested: H2S, H2D, A2L) and Klipper / Moonraker printers (tested: Creality K2 Plus
  with CFS): live state, AMS / CFS slots and spools, errors with levels, cameras, storage browser.
- Operator page, wall monitor, printer pages; works on phones.
- Project catalog with variants, slicer projects per printer model, projects sent by other programs (intake API).
- Print queue with colour rules, plan over all printers, slicing at send time with Bambu Studio or OrcaSlicer,
  printer and plate checks, picture of the sliced print and a confirmation before every start.
- After-print cleanup, photo of every finished print, "print is bad" with reprint.
- Purchases, filament stock, costs, reports (work by hour, month summary), plates and nozzles.
- Windows tray program, installer and portable version; Linux server for x64 and ARM64.
- Fully offline: no internet connection at any time after installation.

[1.0.0]: https://github.com/kuzubov/farmchestra/releases/tag/v1.0.0
