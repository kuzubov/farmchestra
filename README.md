# Farmchestra

**Conduct your 3D printer farm.** Farmchestra is a free, open-source manager for 3D printer farms of any
size and any mix of brands. One small server on a Windows or Linux computer watches every printer, keeps
the print queue, slices and sends the next plate, tells the operator what needs hands, and keeps the
numbers: filament, cost, hours, failures.

> **Fully offline.** Farmchestra needs no internet and never connects to it by itself. It talks only to the
> printers and programs on your local network. (Two buttons in Settings download the error texts of Bambu Lab and Creality when you press them.) No account, no cloud, no telemetry, no update checks, no
> subscription. Your farm works when the internet does not, and nothing about it leaves your building.

Site and documentation: **https://kuzubov.github.io/farmchestra/**

## Printers

| Printers | How | Tested on |
|---|---|---|
| Bambu Lab (LAN mode with access code) | MQTT + FTPS + camera on the local network | H2S, H2D, A2L |
| Klipper / Moonraker | Moonraker API on the local network | Creality K2 Plus (with CFS) |

Other Bambu Lab and Klipper printers speak the same protocols and are expected to work; reports are welcome.
A simulated printer is built in for trying Farmchestra without hardware.

## What it does

- **Every printer at a glance:** state, smooth progress and end time, temperatures, nozzles, AMS / CFS slots and
  spools, errors with their meaning and level, cameras (snapshot and live view), on one page and on a
  **wall monitor** for the workshop screen.
- **Operator page:** what needs hands now, most urgent first: stopped prints, plates to clear, spools to load,
  errors. Sounds and blinking for things that stop a print; "Identify" blinks a printer's light so you find it.
- **Project catalog:** products with variants, slicer projects (3MF) per printer model, photos, notes.
  Projects can also be sent straight from other programs (generators, OrcaSlicer plugin) over a documented API.
- **Print queue:** tasks of plates and copies, colour rules (exact, any colour, same colours on every plate,
  one spool), a plan over all printers with end times, filament needed versus stock.
- **Series production:** say how many good products you need and by when; the farm fills the plates for each printer
  model, plans around your working hours, counts the good ones and prints the bad ones again.
- **Send with confidence:** before a print starts, Farmchestra checks model, nozzle, filament and build plate,
  slices fresh for that printer (Bambu Studio or OrcaSlicer, even switching a project to another printer
  model), shows a picture of what was sliced in the loaded spool colours, and asks you to confirm.
- **After the print:** photo of the finished plate, the print file removed from the printer, videos collected,
  "print is bad" to reprint.
- **Owner side:** filament purchases and stock by material and colour, cost per print (filament and
  electricity), reports (work by hour, month summary), plates and nozzles with wear.
- **Printers find themselves:** network scan, one access code tried on every new Bambu printer, printers that
  changed their IP address are found again automatically. No static addresses needed.
- **Themes:** light and dark, seasons and holidays, changing by themselves with day and night; every screen has its own.
- **Languages:** English, German, French, Italian, Spanish; 24- or 12-hour clock, date order, grams or ounces; every browser has its own.
- **Phone friendly:** every client is a web page; open `http://farmchestra.local` on any device in the network.

## Themes

[![Spring, summer, autumn and winter themes, by day and by night](site/img/themes-seasons.jpg)](https://kuzubov.github.io/farmchestra/themes.html)

24 themes for the farm's pages and the wall monitor: Light, Paper, Dark and Black; the four seasons, Halloween, Christmas,
New Year and Easter, Hearts, and Gears and cars, each by day and by night. Choose in **Settings > This browser > Appearance**;
every browser keeps its own choice.

- **Day and night:** by the clock, at the real sunrise and sunset, or as the device is set.
- **Seasons** can change by themselves, from the first of the month or from the equinox and solstice.
- **Holidays** are off until you tick them; then they come on their days, which you can change.

All pictures and what each setting does: [Themes](https://kuzubov.github.io/farmchestra/themes.html).

## Install

**Windows 10/11 (64-bit):** download `Farmchestra-<version>-setup.exe` from
[Releases](https://github.com/kuzubov/farmchestra/releases/latest) and run it, or use the portable
`Farmchestra-<version>-windows-x64.zip`. Then start **Farmchestra** from the Start menu or desktop: the server
starts and an icon appears by the clock. Open http://localhost:8080.

**Linux (x64 or ARM64, e.g. Raspberry Pi 4/5):** download `farmchestra-server-<version>-linux-<arch>.tar.gz`,
unpack it and run `./farmchestra-server`. See the site for running it as a service.

Optional programs on the same computer: **Bambu Studio** and/or **OrcaSlicer** (to slice projects when printing
from the queue) and **ffmpeg** (camera of Bambu Lab H2/X1 printers). The error texts of Bambu Lab and Creality
belong to them, so they do not come with Farmchestra: download them in Settings if you want them.

Every release lists **SHA256 checksums** (`SHA256SUMS.txt`) and carries a build provenance attestation:
see [Verify a download](https://kuzubov.github.io/farmchestra/verify.html).

## Documentation

- [Getting started](https://kuzubov.github.io/farmchestra/start.html)
- [Themes](https://kuzubov.github.io/farmchestra/themes.html): light and dark, seasons, holidays, day and night
- [Network use and privacy](https://kuzubov.github.io/farmchestra/privacy.html): every connection Farmchestra makes
- [How it works](docs/internals.md) and the [HTTP API](docs/api.md)
- [Changelog](CHANGELOG.md)

## Code signing

The Windows programs and installer are not code-signed yet, so Windows SmartScreen may warn about the installer
("More info", then "Run anyway"). Check the download first: see
[Verify a download](https://kuzubov.github.io/farmchestra/verify.html) and
[Code signing](https://kuzubov.github.io/farmchestra/signing.html). Release files are built only by GitHub Actions
from this repository.

## Privacy

This program will not transfer any information to other networked systems unless specifically requested by
the user or the person installing or operating it. Farmchestra connects only to devices on your local network
(your printers, and the browsers that open its pages). See
[Network use and privacy](https://kuzubov.github.io/farmchestra/privacy.html).

## Contributing and support

Issues and pull requests are welcome: see [CONTRIBUTING.md](CONTRIBUTING.md). Security problems:
[SECURITY.md](SECURITY.md). Please be kind: [Code of Conduct](CODE_OF_CONDUCT.md).

## License

Copyright (C) 2026 The Farmchestra authors.

Farmchestra is free software: you can redistribute it and/or modify it under the terms of the
[GNU Affero General Public License v3.0](LICENSE) as published by the Free Software Foundation (version 3 only).
It is distributed in the hope that it will be useful, but WITHOUT ANY WARRANTY. Third-party components and their
licenses: [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md).

Farmchestra is an independent project, not affiliated with or endorsed by Bambu Lab, Creality or any other printer
maker. Product names are trademarks of their owners and are used only to say which printers work with Farmchestra.
