# Changelog

All notable changes to Farmchestra. Versions follow [Semantic Versioning](https://semver.org/).

## [1.0.0] - unreleased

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
