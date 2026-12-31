# How Farmchestra works

A technical tour of what the server does, for people who want the details. For installing and using
Farmchestra see the [README](../README.md) and the [site](https://kuzubov.github.io/farmchestra/).


- Server in Go, single static program (Windows x64, Linux x64, Linux arm64); on Windows a tray program
  starts and watches it.
- SQLite storage (printers, events).
- Bambu Lab LAN driver (verified on H2S, H2D, A2L): MQTT over TLS, merged delta reports, progress,
  per-extruder temps and nozzles, AMS units (model, serial, humidity, which extruder they feed),
  trays and external spools, HMS errors, firmware versions.
- AMS slots follow the slot sensor (`tray_exist_bits`): filament sensed without a description is
  "unidentified" (the printer's "?"), an emptied slot is empty even when the AMS keeps its old text.
  Spools taken out and put in are events (`spool_removed`, `spool_inserted`, with the running job). A
  spool without a tag put in is "unverified" until someone names it: the AMS gives back the slot's old
  description and does not read tags of spools put in during a print. The farm can name a slot itself
  (`ams_filament_setting` + `extrusion_cali_sel`, type and temperatures from Bambu Studio's presets).
- Descriptions of spools that are gone (`internal/spools/forget.go`): an AMS 2 Pro answers `fail` to `ams_filament_setting` for an
  empty slot, so it cannot be cleared when the spool leaves. The farm keeps in its database since when a slot is empty and whether
  the spool ran out; a spool put in after that (10 s, or at once after a runout or when the slot was empty as the printer came on) gets the slot marked "unverified", and when the
  printer is free, all chips are read and nothing was read for 15 s, the slot is set to an empty description. Up to 3 tries. Seen live: an AMS gives the old description back 1 s after it is done reading, an AMS
  Lite at once, a Creality CFS some 35 s after the spool is in; the farm knows what the slot held before, so the same coming back
  within 90 s is not taken for a name given by a person. An A2L confirms the command after 8 s, a CFS not at all (its slots are read again).
- Printer identity: only IP + access code are configured. The serial comes from SSDP announcements
  (UDP 2021), MAC from the ARP cache; both are stored in SQLite. When a printer stops answering it is
  found again via SSDP, then MAC in the ARP cache, then a subnet sweep + MQTT probe.
- Smooth fractional progress (`internal/progress`): printers only report integer percent and whole
  minutes left, which looks frozen on long prints. The server derives the total duration from
  (percent, remaining), advances progress with the clock, never goes backwards and stays within
  [percent, percent+1). Clients get `progress_exact` + `progress_rate` and animate every second.
- Klipper / Moonraker driver (verified on Creality K2 Plus): live object subscription over the
  Moonraker WebSocket, native fractional progress, estimated time left, Creality CFS units and slots,
  external spool rack; found again after an IP change by its MAC (ARP cache, then port 7125 sweep).
- Printers are managed in the web UI (Settings), stored in SQLite and started/stopped without a
  restart. Network scan: Bambu SSDP announcements plus a sweep for open Bambu MQTT (8883) and
  Moonraker (7125) ports. A Bambu access code typed for one printer is tried on every other new Bambu
  printer when it does not fit, and every printer that accepts it is added (no need to know which
  list entry is which printer on the shelf). A newly added printer shows itself: it blinks its light
  3 times, or, without a light (A series), moves its bed 20 mm forward and back (never while
  printing). "Identify" does the same on demand. Printers listed in an old config file are imported
  once.
- Only `host` (+ `access_code` for Bambu) is needed per printer. The server assigns a stable
  internal id and a human-readable `label` (sticker number, auto 1, 2, 3... or free text such as
  `R2-3-04`); a label can change when a printer moves, the id and history stay.
- Simulated printer (`brand: mock`) for testing without hardware.
- Events derived from state changes: online/offline, print started/paused/resumed/finished/failed, HMS errors.
- Printer error codes (Bambu HMS and print errors) decoded with Bambu's public code catalog. The catalog
  is Bambu Lab's and does not come with Farmchestra; the farm never connects to the internet by itself:
  a button in Settings has the server download it (internal/hms/download.go, called from nowhere else), or the user imports a file saved
  on another computer (codes change only with new firmware).
  A Creality printer sends a key and a few words (`key839`); Creality's own number is 2000 + the key (FR2839). The texts are the table
  `printerCode` in the biggest script of Creality Print's device page, published on GitHub (internal/hms/creality.go): same rule, a button or an
  import. The file name changes with each version, so the folder is listed first. Kept as `creality_en.json` in the data folder.
  A critical error keeps the farm from sending prints. Some stay in the printer's list after their cause is gone, so a person can confirm
  that they checked the printer (internal/hub/checked.go): the error is then a reminder on that printer until it drops it or a new
  print error comes.
  Without it a code is shown with a link to Bambu's wiki. Each code has a level
  (critical / warning / info / ignore) derived from its severity; farm-wide rules with a note override
  it. Ignored codes are hidden and produce no events. Active codes survive a server restart, so they
  are not reported again.
- Printer storage: Bambu over FTPS (port 990, microSD or USB drive), Klipper over the Moonraker file
  API. Scanned at start and every 6 hours while not printing, or on demand: used space by category
  (print files, camera recordings, timelapse, printer system, other), free space where the printer
  reports it (Moonraker; Bambu does not), card state from the Bambu report. File browser with
  deletion; firmware folders are protected, print files cannot be deleted while printing.
- Print jobs are recorded (start, end, result, file). After a print (3 min delay) videos recorded
  during it (camera recordings, timelapses) are downloaded to `media_dir/<printer>/<date>_job<N>_<name>/`,
  linked to the job and deleted from the printer; after a successful print the print file is deleted
  (kept after a failure). Both are switchable in `after_print`. Files can also be moved to the server
  by hand from the file browser (download, verify size, then delete).
- Camera recording (Bambu continuous recording to the printer storage) is off by default: the server
  turns it off whenever it finds it on. A person can record the next print only (not remembered,
  back to off after that print or a server restart) or every print (stored). The UI warns before
  enabling it: storage use, moving videos after each print, slow transfer measured per printer
  (A2L ~0.17 MB/s vs H2S ~9.5 MB/s), no chamber light on A-series. Timelapse is left to the slicer.
- Operator UI (Svelte, `web/`): printer list with filters and search, printer page (job, temperatures,
  filament, device info, event history), label/name editing, commands: pause, resume, stop (with
  confirmation), chamber light. Commands wait for the printer's acknowledgement.
- Print projects (Projects page): a catalog of things to print. Each project is a folder
  `<data_dir>/projects/<name>_P0012/` with `source/` (models: the clean original geometry), `slicer/`
  (slicer 3MF projects with print settings, one per variant), `photos/`, `other/` and a readable
  `project.json`. Print files (G-code, .gcode.3mf) are not kept: uploads of them are refused, and a
  `print/` folder or G-code put there by hand is ignored. Files dropped into the window go to the folder
  of their kind; files put into the folder by hand (or saved from a slicer) are picked up when the
  project is opened. 3MF files are read: printer model, nozzle, layer height, plates and their objects,
  filaments with colours, preview picture.
  Categories (shop-like, one level, managed on the Projects page) group the products: every project is
  in one category or none; the catalog shows them as tabs, sorted by recent change or by name.
  Variants (a size, a font, ...) are sub-folders of `slicer/` (`slicer/50mm/x.3mf`); files right in
  `slicer/` are the main variant; models and photos are shared. A variant has ONE slicer project, made
  for any printer model of the farm (a second one replaces it after asking); the farm switches it to
  the other models (see Switching). The project page lists each variant with its plates and pieces
  per plate for every printer model (own, "switched from ...", or why it cannot print there, e.g.
  "does not fit"), the flag "only on its own printer model" (`slicer/<variant>/.variant.json`), and
  creates, renames and deletes variants. A
  project has a kind (catalog item printed again on request, or one-off custom order), tags, notes,
  archive flag, and allowed / denied printer groups and printers; the project page lists the printers
  it may go to and whether a slicer project for each printer model is there. Folder names are ASCII
  (Cyrillic names are transliterated). "Open" starts the slicer on the server computer (3MF and model
  files only).
- Slicing: each slicer project (3MF) is read (printer model, nozzle, filaments) and sliced in the
  background on the server into a hidden cache (`.farm/cache/`), only for the time, weight and
  filament estimates and the checks: Bambu Studio projects with Bambu Studio, OrcaSlicer projects
  with OrcaSlicer (Settings > Slicers and presets can name the slicer per printer model); Bambu
  printers get one `.gcode.3mf` with every plate, others `.gcode` per plate (Creality Print has no
  command-line slicing and its projects do not load in OrcaSlicer). Every project is also sliced
  switched to each other printer model it can go to (`.farm/cache/<file id>-<model>/`). Starting a print slices the project again at that
  moment, checks the fresh file, uploads it and starts it, so the print is always the project as it is
  now (colours, material, plate type). After the print videos and timelapses go to the media folder and
  the file is deleted from the printer; a print is never started again from a file left on the printer.
- Problems of a project (`internal/projects/findings.go`, `mesh.go`, kept as `findings.json` next to the cached slicing, for the project's own model
  only): the slicer's messages come from `sliced_plates[].warning_message` in Bambu Studio's `result.json` and from the `<warning>` lines of the
  sliced 3MF; Bambu Studio prints nothing on the console. A bare code -100 is sliced once more with OrcaSlicer, which writes the reason
  to stderr. Code -101 (paths cross) and -104 (outside the bed) lead to the wipe tower. Neither slicer reports open edges, so the farm looks for edges used
  in one direction only (vertices at one place count as one) and closes each hole with the triangles of the smallest area, added after the existing ones so
  that painted colours stay. A repair is made in `.farm/fix/`, sliced and checked there, then put in the place of the file.
- Switching a project to another printer model: OrcaSlicer's system presets are packed in a format
  the farm cannot read, so the Orca plugin ("Send to farm") sends them flattened (`POST /api/presets`,
  kept in `<data_dir>/presets/orca.json`). For a printer model the farm builds the project's
  `project_settings.config` from the project's settings, then every setting of the target printer
  preset (same nozzle size), the process preset (same name for that printer, else the standard one of
  the same layer height, else the nearest layer height) and the filament presets (same name, else
  `Generic <type>`; filament settings one block per filament), then the settings the person changed
  over the presets (`different_settings_to_system`: process and each filament; the old printer's own
  changes are dropped); settings sized per extruder follow the new printer. The objects keep their
  layout: the slicers keep all plates in one space (plate i at column/row times 1.2 x bed size) and do
  not move objects when the bed size changes, so the farm moves the build items of every plate to the
  new plate origin, centred on the new bed (the wipe tower too). A model is not offered when a plate
  does not fit its bed (checked from the 3MF geometry when the file is read, and again after slicing:
  every object of every plate must be in the sliced file), when the presets are missing, when the
  project uses nozzles of two sizes, or when the variant is locked to its own model. A project
  switched to a Bambu Lab model set to Bambu Studio (Settings, slicers) is sliced with Bambu Studio:
  it takes the presets by name (OrcaSlicer's Bambu Lab system presets have the same names) and the
  changes listed in different_settings_to_system. Every other switched project is sliced with
  OrcaSlicer. OrcaSlicer 2.5 slices thin meshes badly (first layer split into tiny loops, wider
  strands): Bambu Studio is the better choice for Bambu Lab printers.
- Print queue (Queue page): printing is started only from here. A task is a variant of a product,
  every plate of it printed a number of times ("sets"). It names no printer and no slots: the
  variant's project is printed on its own printer model and on every model it can be switched to
  (the same plates), and each plate goes to whichever of those printers a person chooses. Tasks are added on the Queue page or with
  "Queue..." at a variant on the product page. For every open task the queue lists the printers it
  may go to (allowed groups of the product, a slicer project for the model); free ones (online, idle,
  bed confirmed clear) come checked for every plate still to start: nozzle, filament, printer state,
  storage, errors. Filament rule of a task: "exactly as in the file" (each colour of the 3MF must be
  loaded: CIELAB delta E up to 5 the same colour, up to 15 another shade with a warning; otherwise the
  check says what is missing) or "choose at start" (same material, any colour: the person picks the
  slot for each colour of the file when starting; the farm proposes the nearest colours,
  never two spools of one colour (linked in the printer, or delta E up to 10) for two colours of the file; when a person
  picks a spool, the colours they did not pick themselves move to the spool with the most contrast, `web/src/lib/contrast.ts`; the farm refuses
  an empty slot or another material; two colours of the file in one slot print as one, see below) or "same colours on every
  plate" (as "choose at start", but the material and colour each filament gets at the first start of
  any plate of the task are fixed for the task: every other plate must be printed with them, so a set
  of many plates sent to many printers comes out alike; the colours are fixed before the send, so a
  plate started meanwhile on another printer already takes them, let go when the send fails, and can
  be reset on the task) or "one spool for all colours" (every colour of the file from one slot of the
  material, any colour; the farm proposes the slot nearest to the colour the plate uses most; the
  colour of the first plate started is fixed for the whole task like under "same colours", every
  filament of every other plate must be printed in it, and it can be reset on the task).
  Above the tasks, "Filament for the queue" sums the filament the plates left of the active tasks take per
  stock line (Manage > Stock) against what is left, and names what is short or not in stock; a task's
  "Left to print" says so per colour too.
  An unfolded task shows the filament each plate takes (grams per filament of the file, from the
  background slicing of the first printer model sliced) and the totals per colour for the copies left
  to print and for the whole task, with the print time; under "one spool" the colours add up to one
  spool of the material, under "same colours" the fixed colours count. Plates not sliced yet are
  counted apart.
  Series (Production page, `series` table, internal/queue/series.go): serial tasks made together under one
  name; a row is a task with `tasks.series_id`, so the queue plans and prints it like any other. The status
  of a series is that of its rows; `tasks.only_printers` limits the printers they may go to.
  Automatic layout (`tasks.auto_copies`, internal/projects/copies.go): the farm writes n copies of the build into
  the 3MF and has the slicer arrange them (`--arrange 1`, about 1-3 s); they fit when all stay on the first plate. The
  arranged file gets the project's own settings back (only the wipe tower moves) and is sliced as usual. The most
  copies per printer model is searched once in the background and kept in `.farm/cache/<file>-layout-<model>.json`
  with the times of one copy and of the full plate; the times between are interpolated (a print is a fixed part plus about
  the same for each copy). A print gets as many copies as are still missing, at most the full plate (copiesFor; Plan.trim
  in the plan). The arranger ignores what each nozzle of an H2D reaches (the slicer then refuses the
  plate), so it is given a bed as large as the common part and the layout is moved there.
  Several products on one plate (internal/projects/combine.go and mix.go, internal/queue/mixed.go): the farm writes one
  slicer project with one of each product into a one-off project, for every printer model all of them have a project
  for. Identical filaments are joined and the others renumbered (also in painted triangles); settings an object can have of its own
  go to the objects, any other difference is refused. Objects are named "K1 ...", "K2 ..." after their kind, as the
  slicers renumber them; object and mesh ids and UUIDs must be unique in the project, or Bambu Studio takes one mesh for
  another. `Metadata/farm_mix.json` lists the kinds and the set: a small whole number of each in the shares of the amounts. The
  layout counts whole sets; a print takes min(left, sets on the plate) of each kind, so it always fits. The counts are in `task_kinds` and
  `print_jobs.kinds`; the plate of the task holds the sums (a surplus of one kind does not stand in for another).
  A project no print was started from is removed with its series, others by the one-off cleanup.
  Serial tasks (`tasks.pieces` > 0, always rows of a series): the counts of their plates are good pieces. A print carries the
  pieces on its plate (`print_jobs.pieces`: `task_plates.per_plate` of the slicer project's model, else
  the objects on the plate) and the good ones (`print_jobs.good`: all when it finishes, corrected at
  "Bed is clear" or later), and every change of `good` moves the plate's done count by the difference.
  Their plan (internal/queue/serial.go) finds the earliest time by which the printers together give
  enough pieces, then drops the prints not needed.
  With working hours set, a due time or the quiet hours rule (internal/queue/hours.go, calendar.go), a series of one plate is planned on a
  5-minute grid instead: dynamic programming over the time of one printer finds the most pieces it can give by a
  moment, a plate being started only while somebody is there (15 minutes kept free before they leave and before the quiet
  hours) and sized from 1 to the full plate; then the earliest moment by which all printers together
  give enough. With a due time the most pieces by then come first, the rest after it. A printer that is free now may
  start at once whatever the hours. Everything else keeps its split and only has its starts moved to allowed
  times. The plan is a proposal: a person starts each plate, the size it proposes (`copies`) goes with the start.
  The forecast of a new series plans it after everything the queue will print. The Queue page offers another size or
  another plate when a spool with a known rest would run out (web/src/lib/leftover.ts, 10 g kept back); slots
  linked for backup and spools without a chip are left out. The reports count a series in finished products
  (internal/manage/products.go); a mixed print is divided between its products by weight.
  Plan: for every active task the queue proposes which of its plates left each printer should print
  so that the whole task ends earliest (printers differ in speed, plates in length). Time of a plate
  on a printer = the slicer's estimate for its model x the printer's pace (median real time / estimate
  of its last 10 finished farm prints of 20+ minutes, preparation included) + 3 minutes to slice and
  send; a busy printer is free when its print ends (the printer's remaining time, else the open job's
  estimate). The split is the best one (branch and bound; past 300k steps the best found after a
  local search), each printer's plates longest first; tasks are planned in queue order, each after
  the plans of the tasks before. The task shows the planned end (and the end with plates in number
  order when later), each printer's plates; a free printer gets the planned plate preselected and
  marked "planned", and every plate offered shows when it would end if started now (amber after
  23:00). The person still starts every plate; the plan is made again on every look.
  Filaments of the file that go to one slot (chosen so, or under "one spool") are printed as one: the
  farm slices a copy of the project with every part, height range and feature of the later filament
  on the first one (painted colours are dropped when all filaments become one), so the print has no
  colour changes, purges or prime tower. Filament presets follow the spools loaded: a Bambu Lab printer reports
  each slot's filament id (e.g. GFA19), which names a system filament preset of the installed Bambu
  Studio ("Bambu PLA Pure"); when that is another preset than the project's for the filament (or the
  system preset the project's own one comes from), the plate is sliced with the spool's preset
  (PLA Pure loaded, the project made with PLA Matte; support filaments too). When the farm does not
  know the spool or has no such preset, the project's preset stays and the check says so. A spool of
  another colour than the project's filament (colour rule "manual", or a colour only close; Bambu
  Studio's own "same colour" limit, DeltaE 2000 <= 5) is written into the project before a Bambu
  Studio slicing, and the flushing volumes to and from that filament are worked out again for the real
  colours the way Bambu Studio does it (`internal/projects/flush.go`, ported from Bambu Studio: its
  measured tables in `resources/flush` next to bambu-studio.exe, else its colour formula, plus the
  nozzle volume, at most 900 mm3). The command-line slicer takes the project's matrix as it is, so a
  white filament printed black and a black one printed white would otherwise get the short
  white-to-black flush before the white. Volumes between filaments that keep their colour stay as the
  project has them, except in a project switched to another Bambu Lab model (H2S project on the A2L or
  H2D): there every volume is worked out again for the nozzle of the new model, as the old model's
  matrix does not fit it. Otherwise nothing is adapted
  except the slot: Bambu gets the AMS mapping with the print command, for Creality the tool numbers in
  the G-code are pointed at the CFS slots (T0 -> T3), so spools are never moved. The picture the
  printer shows on its screen is drawn by the farm from the sliced G-code, in the colours of the spools
  it prints from (colour changes by height too): Bambu Lab shows `plate_N_small.png` of the
  .gcode.3mf (the farm puts a 512 px picture there and in `plate_N.png`), the Creality K2 the first
  `; thumbnail begin 300x300` PNG block of the G-code. A picture that cannot be drawn does not stop
  the print (Settings > Slicers and presets can leave the picture as the slicer made it). Light and
  shade are even for every colour: black is lifted to a dark grey and white toned down a little, so
  both keep their relief. Nothing starts by itself, and every start is confirmed: "Start here"
  slices the plate for the printer and shows it as sliced (a picture in the colours of the spools it
  takes, time, grams, slots; click the picture for a large one); "Start print" sends and starts it,
  "Cancel" drops it (a timelapse can be asked for on Bambu). The confirmed picture is kept with the
  job, next to the photo of the print, in `<media>/photos/<project>/` (`..._sliced.png`). That
  photo is taken by the printer's camera when the last layer starts (the head may show, but nobody
  called by the finish chime has taken the print off yet); a print that fails or is canceled is
  photographed 15 s after its end instead.
  When the send is done the page plays a short rising tone (a low falling one when the start failed),
  so the person can go on with the next plate without watching the page; the operator page's Sound
  button turns it off too. The colour rule of a task can change only until a plate of it is started
  (a print recorded, sent, or a plate counted done); after that it is fixed (API: 400).
  A finished print counts the plate as done; a failed or stopped one goes back to "left", so a plate
  is never printed more often than asked. Prints sent but not started yet count as printing. Needed
  and done counts can be corrected per plate; a task is done when every plate has its copies, and
  opens again when more are asked for. Tasks can be reordered, paused and removed (not while
  printing).
- Cameras: "Snapshot" (one picture, no updates, for a busy network) and "Live" (a live view while
  the window is open; closing it stops the stream) on the printer cards and pages of the operator UI
  and on the wall monitor. Bambu H2/X1 series: RTSPS on port 322 (H.264), decoded on the server with
  ffmpeg (`ffmpeg` in config.yaml, else PATH or `%LOCALAPPDATA%/Programs/ffmpeg/bin`); Bambu A/P
  series: the JPEG stream on port 6000; Klipper: the webcams Moonraker lists. A snapshot is shared
  with other viewers for 2 s; at most 3 live views at once (MJPEG, 8 frames a second, up to 1280 px).
- Bed confirmation: when a print ends (finished, failed or stopped by the user) the printer shows
  "remove print" and takes no print from the farm until "Bed is clear" is pressed. An H2S or H2D then looks
  at its bed first (internal/plates/bedcheck.go, bambu/bedcheck.go): `G28 X`, `G150.3`, then `M972 S26 P0 C0` on a textured PEI plate or
  `M972 S36 P0 C0 X1` on others, the "foreign object detection" of the slicer's start G-code, without homing in Z. The printer reports the
  steps it runs; the last one, `M972 S26|S36 P1 C0 I1` or `I0`, tells whether something is there. It raises no error outside a print. A
  person can pass a false alarm; a printer that is off, prints already or has no such check is not asked. The same look comes
  before the farm has a printer read its plate, unless the bed was seen empty in the last 10 minutes or a person vouched for it since the
  last print: reading homes in Z. When something is seen then, "Bed is clear" is taken back (jobs.StillOnBed) and nothing is printed; when the
  look does not work, the printer does not read its plate and the camera is asked. An error of the printer during a look or while it reads its
  plate ends it, and nothing is printed. A stopped print
  needs the reason first: a usual one or the user's own words. When the printer stopped it itself,
  what it reported is filled in for the user to check. Reasons are kept in the job history. Printer warnings left
  at the end of a print (e.g. a loose belt) are written to the job as "needs attention". Only codes that
  stop the print are critical. The printer's own calibration shows as "calibrating" with its stage.
- Printer groups (Settings): "All printers" and one group per printer model are automatic; the user
  makes their own groups from any printers. Print projects will name groups and single printers to
  allow or deny (allowed minus denied).
- Data folder: everything the server stores lives in one folder (`data_dir`), each part in its own
  sub-folder: `farm.db`, `projects/`, `media/`, `backups/`, `logs/` (server log `farmchestra.log`), `raw/`.
  Settings shows the sizes and moves the folder elsewhere: the server stops, moves everything (rename on
  the same disk, copy then delete across disks, rolled back on failure), rewrites `data_dir` in the config
  file and starts again by itself. Media paths are stored relative to the media folder.
- Manager (menu "Manager"): Reports - a month at a time: queue tasks done, prints by outcome (good,
  rejected, failed, stopped), print hours, utilization (hours printed of all hours of the month so far:
  1 hour a day = 4.2%), filament used by material and colour, money spent; per printer; the last 12
  months. Purchases - orders of filament, nozzles, build plates, printer parts and other consumables:
  date, shop, link, bundle (one price for everything) or prices per line, currency; filament lines
  carry brand, material, colour, spools and weight. A colour name sets the colour (web/src/lib/colours.ts):
  first names of own purchases and counts, then the table colourTable.ts (made by build/colour_names.py from
  open filament data, loaded by the browser when a colour field is shown), then the longest known part of the
  name; a colour picked by hand stays. An unknown name leaves the colour empty, which cannot be saved.
  See-through filament carries its mark in the colour, `#RRGGBB80` (any alpha below FF is read as that, `00000000` as clear), the way Bambu Lab
  writes it on chips and in slots. `colorlab.Distance` puts see-through and solid 100 apart, more than every limit in use, so they never match, while
  the nearest tint stays the nearest. A CFS has no alpha: `hub.WriteSlot` keeps the mark (setting `slots.see_through`) and puts it back on what the
  printer reports, until the slot is empty or shows another colour. Slicers and pictures get the tint only. UI: `web/src/lib/swatch.ts`.
  Filament stock - by material and colour (all
  brands together, colours that look alike are one line): the last shelf count or the first purchase,
  plus purchases, minus what the prints used since (slicer weights, not weighed; prints before are
  not counted); filament printed that is in no line is listed apart. "Write off" takes
  a part or all of a line off (filament_writeoffs, for spools without a chip); a line written off whole leaves
  the shelf, and prints of its colour count as not in the stock until it is bought or counted again. A shelf count ("Count") sets the
  amount, for spools bought before purchases were recorded or to correct drift. Build plates - every
  physical plate one by one (type, name, 1 or 2 sides, the printer it belongs to, a mark for a camera
  later): prints, hours and filament per material on it in all and per side, the printer it is on now;
  "Thrown away" with the reason keeps its totals, and "How long plates last" averages them per type.
  Every print records the plate on the printer at its start (type, plate, side; also prints started at
  the printer) and a plate read or set while it prints replaces it. Which plate it is: chosen with its
  side next to "Plate" on the printer, else the same plate when the printer reads the same type again,
  else the one active plate of that type the printer owns (or the one that belongs to no printer and is
  on none); otherwise not known.
- Database backup (Settings): a copy of `farm.db` (`VACUUM INTO`, consistent while the server runs) into
  `backups/farm-YYYYMMDD-HHMMSS.db` every day at a set time (default 03:00) and at start when the newest copy
  is older than a day; the newest N copies are kept (default 14). "Back up now" makes one right away.
- Wall monitor at `/monitor/` with live WebSocket updates. Advertised over mDNS (own responder, A record for `<hostname>.local`) as `http://farmchestra.local`, so phones on the LAN can open it by name. The server answers on port 80 as well as `listen` (config `listen_also`, skipped with a warning when the port is busy), so the address needs no port.
- Prints the farm did not send (`internal/jobs/direct.go`): the print file on the printer says how much filament each colour takes. Only its last
  512 KB are read (FTP `REST`, HTTP `Range`): a 3MF is a ZIP with its list of contents and `slice_info.config` at the end, G-code of Orca and
  Creality Print ends with the estimates; the whole file is read when that does not work. It is tried at the start, up to four times more while it
  prints, and for the last time before the after-print cleanup deletes the file. The slots: Bambu printers repeat the start command of any sender in
  their reports (`ams_mapping2`, the plate in `param`; an A2L tells the slots nowhere else), an H2 also has `mapping` (AMS unit * 256 + slot, as it
  is now, changing at a runout); on a K2 tool N is slot N of the CFS (`box.map`). A slot not named is the only one with that material and colour, else
  not known: the grams then count by the colour in the file.
- Prints that began while the server was off: the start is the slicer's time less the time left on the printer (`elapsed` in
  `internal/jobs/direct.go`; a K2 tells how long it has been printing), not before the end of the print before; `print_jobs.start_estimated`.
  Prints that ended while it was off: `internal/jobs/offend.go`. A print that began and ended while it was off is not recorded.
- Linked spools: spools the printer itself switches between when one runs out (Bambu AMS filament
  backup, reported per extruder as `filam_bak` slot masks; Creality CFS auto refill, `same_material`
  groups) carry a chain badge with their group number on the printer page, the operator page's slot
  maps and the wall monitor; the tooltip names the other slots. The groups are the printer's own, as
  it reports them now (a spool taken out leaves its group at once). The printer's note "ran out and
  automatically switched to the slot with the same filament" is info, not a task; a runout with
  nothing to switch to still stops the print.
- Leftovers mode (Operator > Leftovers, `internal/spools/leftovers.go`): an AMS goes on by itself only with a slot of the same preset
  and colour, so the farm tells the printer one made-up colour for all slots of a nozzle and keeps what is really in them. Slots
  with a chip take it too (tried on an A2L): the printer forgets the chip until it reads it again, so automatic chip reading
  is off meanwhile and the chips are read at the end. Parts of prints carry the real type and colour (`spool_feeds.type`,
  `color`; `-` = not taken off the stock), which stock, costs and reports use. After a runout the AMS goes to the lowest filled
  slot; to keep the order an emptied slot is to be filled only when no spool waits in a higher one. Slots are described
  only while the printer is free; spools put in during a print are taken as planned.
- Filament by spool (Manager > Spools, package `spools`): a spool with a Bambu chip has an id, so what the prints take is
  counted per spool in any slot of any printer. The farm counts by itself: a spool first seen holds what its chip says
  (usually 1000 g), and the prints are taken off. What an AMS measures is rough (an AMS Lite measures nothing) and only shown
  beside the count; when the first measurement is far below it, the page asks whether the spool was used before. A print is booked in parts (`spool_feeds`), one per spool that fed it, split by the
  progress at the change. What was printed before the chip of a spool put in during a print was read is booked to it
  afterwards. A slot goes empty up to 8 minutes before the printer reports the runout (the tail still feeds, a new spool may
  be in the slot by then), so the end belongs to the spool that left the slot. At that moment the count is compared with what
  was on the spool. A person can write a spool off before its end, with the grams left on it if known. From 3 spools followed from new to the end the middle ratio corrects the count. In the slots of a
  printer that cannot read the chip (Creality CFS) a person picks the spool from the known ones; the choice ends when the slot
  goes empty. Spools without a chip cannot be told apart: only their runouts are counted, by material and colour, as a check
  of the stock. Prints the farm did not send have no known filament use and are not counted.
- Runout on a Creality K2 (`moonraker/watch.go`, `operator/autoresume.go`): the CFS raises `box.filament_useup` when a spool ends
  (12 minutes before the stop in the recorded case), the print pauses when the tube is empty and the printer sends
  `!! {"code":"key839", "values":[unit, "slot"]}` once. The flag stays on after a print until the next one loads its filament, so only a
  rise seen during a print counts. A stop with `key839` is resumed by the farm once a spool is in that slot for 15 s, one try,
  given up after 5 minutes or a new error. After Resume a K2 stays "paused" for about 2 minutes; `idle_timeout` "Printing" tells
  that it works (`resuming`). Moonraker answers pause and resume only when they are done, so the farm waits 5 s for a refusal.
  If the farm server is restarted during such a pause, the person presses Resume: the reason is no longer known.
  `testdata/k2plus_runout.jsonl` is the recorded case.
- Themes of the UI: every colour is a variable of `web/public/themes.css`, one block per theme (`data-theme` on the page root) over what all light or all
  dark themes share (`data-tone`). Components use the variables only; fixed colours are left for filament, colour pickers and the hours report, a white sheet.
  A new theme is a block there and a line in `web/public/theme.js`; `build/check_themes.py` (also in CI) checks its contrast. The choice (one,
  day and night by the clock or by the sun, as the device) is kept in the browser (`localStorage`), not in the farm; `theme.js` is a plain script in the head, so the theme is on before the first
  paint. While printing the page wears the light theme. The wall monitor loads the same two files and adds its own colours (states, alerts) per tone in its
  `style.css`; camera tiles are dark in every theme (text over a picture). Without a built UI it is dark. Seasons, holidays, hearts and gears have a picture behind the page: `web/public/scenes.js`, SVG
  drawn by script in layers (stars, sun or moon, clouds, ground, falling things) so that they can be animated later; loaded only when such a theme or its preview
  is shown. "By season" (`season-day`, `season-night`) stands for the season it is now.
- Holidays (`theme.js`, `holidays` of the choice): a holiday that is on replaces the chosen theme on its days, as light or as dark as that one; of two at once
  the shorter one is shown.
- Region of the browser (`web/public/region.js`, also `localStorage`): the place is the city of the device's time zone (`zones.js`, made by
  `build/time_zones.py` from the IANA database), another city or own coordinates; from it come sunrise and sunset (to a minute or two), the height and direction
  of the sun, and the half of the world for the seasons. Seasons begin on the 1st of the month or at the equinoxes and solstices.
  The same choice holds the language, the clock, the order of dates and the unit of weight; empty means as the device.
- Languages: the English text is the key. `web/build/texts.js` wraps the texts of the Svelte markup at build, scripts call `say` and `plural`
  (`web/src/lib/lang.ts`), the wall monitor has its own `say` and `data-text` elements. `region.js` loads the catalog of the language
  (`web/public/lang/<code>.js`) before the app, English needs none; changing the language reloads the page. The server, its database and its log speak English:
  the page translates a message when it shows it (`serverText`), by the patterns of `web/build/lang-server.json`. A text without a translation shows in English.
  `web/build/lang.js` (part of `npm run check`) finds missing and stale texts and wrong placeholders. Texts that a printer sends are not translated.
- Operator page (`#/operator`, first menu item): what a person has to do at the printers, most urgent first - stopped prints (a runout shows the slot and asks what was put in: the same filament or another), errors while printing, plates to clear, spools without a tag to name. Tasks close by themselves when the printer reports the thing done; an unanswered spool question counts as the same filament. A runout card draws every slot of the printer big (for a phone at the printer): the slot that ran empty blinks "PUT HERE" with the colour of the spool that goes in, the card says when a spool is in, "Confirm" records the same filament (or another one), and "Resume print" resumes it from the farm. A spool without a tag named while the printer prints is told to the printer (its slot description) when the print is over, if it still does not know it; on a Creality CFS the farm writes the slot over the printer's websocket (port 9999, untested live yet). "Blink printer" flashes the light of a Creality K2 too (output_pin LED). "Spools" on the operator page sets what each slot holds from the filament stock (material and colour as bought, plus the Bambu preset; on a K2 the material code of a slot of that material) instead of the printer's colour palette: tap a slot, tap a stock line, repeat for every slot, then one Confirm sends them all. Printers with a spool the printer does not know (or an open slot question) come first and open; the others are folded. On a phone the menu folds into one button and the camera buttons are hidden. A printer that prints is told when the print is over (kept in the database, so a restart does not lose it; listed as waiting, can be cancelled). The wall monitor shows stopped prints as a blinking red bar (and blinks the printer's card) and things to check as a yellow bar, in both views. A print the printer stopped itself (failed) counts as stopped too: red bar, alarm, a pop-up note on the operator page, until the plate is cleared. A finished print shows a green bar (blinking for the first minute) until the plate is cleared. "Sound: on" plays an alarm when a print stops and a soft chime when one finishes; the operator page also pops up a note for each stopped or finished print. The sounds are the farm's own tones made in the browser. After a reload (the monitor reloads itself when the server restarts) the browser blocks sound until the page is clicked once: the button then blinks "Sound: click to allow", and any click on the page allows it. A wall screen can skip that with Chrome started with `--autoplay-policy=no-user-gesture-required`.
- Installable on phones and desktops ("Add to Home Screen"): web app manifests and icons for the operator UI (`/`) and the wall monitor (`/monitor/`). There is no service worker: it needs HTTPS, and the farm runs on plain HTTP in the LAN.
