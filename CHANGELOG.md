# Changelog

All notable changes to Farmchestra. Versions follow [Semantic Versioning](https://semver.org/).

## [Unreleased]

- Queue: the choice of a slot shows how much filament is left. Spools with a chip show what is on the spool, the others what the filament stock has of
  that material and colour; the grams the plate takes stand next to it. When the chosen filament may not be enough, the farm says so, there and in the
  window before the start. It is only a warning: the print can be started.
- Queue: the filament that prints running now will take is no longer counted as free stock.

## [1.5.4] - 2027-01-01

- H2D: a project in several colours printed from one nozzle could lose a colour on its upper layers (a coloured ring of 5 mm came out with only its
  last layers in colour, and the wipe tower ended after a few layers). It is a mistake of Bambu Studio that the farm already corrected for the H2S and
  the A2L; on the H2D it was checked only with a nozzle for each colour. Now the print file itself is compared before every print, also when only
  some things of a plate are printed again.

## [1.5.3] - 2027-01-01

- One bad thing on a plate of many no longer costs the whole plate. "Print is bad" asks whether everything is bad or only some of it; the bad ones
  are chosen by name or by a click on a picture of the plate, and the queue prints only them again, or the whole plate. It works for the parts of one
  object too, when they do not touch. The rest of the plate stays counted as good, and the reports count only the bad share.
- "Found a bad one" finds the plate by the name of a thing on it, and can mark and print again only that thing, also long after the print.
- Letters named by their character code in the project (`glyph_0058`) are shown as the letter.
- A2L: the number of filament changes was one too low for files sliced by Bambu Studio (0 for a print in two colours). The prints themselves were right.
- A variant whose slicer project was replaced by one with other plates: whole sets are counted again (the sets of the old project plus those of the
  new one), on the product page and in the cost report. Before, the farm went on waiting for plates that are gone.
- "Found a bad one" of a print made before its slicer project was replaced says so, no longer shows the things of the new plate as if they were on the
  old one, and prints again only when asked.

## [1.5.2] - 2026-12-31

- Wipe tower check: a tower inside the opening of a part (a frame, a ring) is no longer reported as standing on the part. The farm looks at the real
  ground of the part with its openings, not at the line around it.

## [1.5.1] - 2026-12-31

- The farm is ready within seconds after a start: what was read from the sliced files is kept. Before, the Queue page stayed blank for up to a minute
  while they were all read again; it now also says that it is loading.
- Printing within what is left on a spool (spools with a chip): when the next plate would run a spool empty, the Queue page says so and offers the
  plates of the queue, or the number of products, the spool is enough for. A spool that is nearly empty can be used up with more products than
  are missing. The farm only offers; a person chooses.
- The forecast of a new series counts what the queue will print before it, and the products above it in the same series; it also says when the series
  would be ready as the first in the queue.
- "Spare for bad ones" of a series: the farm shows how many products came out bad in the last prints of that product and suggests the percent.
- The reports count a series in finished products: cost per good product, bad share, what was printed. A plate shared by several products is divided
  between them by weight.

## [1.5.0] - 2026-12-31

- What the slicer says about a project is shown, on the project page and in the queue: its own reason instead of "Failed slicing the model", and its
  warnings when it sliced the project all the same. When Bambu Studio gives no reason, OrcaSlicer is asked for one. Warnings a farm can do nothing
  about (kind of timelapse, bed temperature of PLA) are left out.
- The farm checks the models itself for surfaces that are not closed: the slicers print such models without a word, sometimes with layers missing.
- "Repair and save in the project": the farm moves a wipe tower that stands on the parts or over the edge of the bed, closes holes in a model, and lowers a wall
  transition angle at which Arachne walls fail. It repairs a copy, slices it, and only when that works puts it in the place of the file, so
  later prints use the repaired project.
- A project too big for the printer model it was made for is no longer shown as "slicing failed": it is not used on that model and prints on the
  ones it fits. Only a project that no printer of the farm can print is reported as a problem, in the queue too.
- The search on the Projects page finds one-off products from every tab, and a one-off product tells in how many days the farm deletes it.
- "Bed is clear" is checked: a Bambu Lab H2S or H2D looks at its bed with its camera first (about half a minute) and the farm does not take the
  confirmation when the printer still sees something there. "I looked myself: it is clear" is the way past a false alarm.
  It also looks before the farm has it read its build plate; something seen there takes "Bed is clear" back and stops the start.
- An error a printer keeps showing after its cause is gone no longer locks the printer: "I checked it: the printer is fine" on the Operator page and on
  the page of the printer lets the farm send prints again. A new error asks again.
- Settings > Error code catalog: a button each downloads the error texts of Bambu Lab and of Creality and installs them. They are the only thing
  Farmchestra gets from the internet, only when the button is pressed; files saved on another computer can be imported. An error of a Creality
  printer then shows Creality's code and text (FR2839) with a link to its wiki.
- Prints forgotten on the bed: when the printer stops with an error while the farm checks its build plate (homing fails), the start ends at once and says to
  look at the bed. Before, the farm waited out the check, asked the camera instead and went on slicing.
- Pale pink, pale blue and the like no longer count as white or beige in the filament stock, the costs and the filament report.
- Transparent filament is a filament of its own: "transparent" can be ticked beside every filament colour, clear or with a tint, and names like "Transparent
  Red" or "Crystal clear" tick it by themselves. Its swatch is half chequered and says "transparent" in the slots, the stock, the operator page, the
  queue and the reports, and it is counted, priced and loaded apart from the solid colour: a white part never takes the clear spool by itself.
  Bambu Lab spools with a chip bring the mark along; for a Creality CFS, which has no place for it, the farm keeps it as long as the spool is in.
- The server log no longer gets a line every minute for each printer that is switched off: the first failure, each new reason, one reminder a day, and
  how long the printer was away.
- Files left in a project's work folder by a server that was ended in the middle of slicing or sending are removed at the next start.

## [1.4.0] - 2026-12-29

- Languages: German, French, Italian and Spanish next to English, for the farm's pages and the wall monitor, with what the farm itself says (events,
  warnings, reasons why a print cannot start). A browser takes the language of its device; another one is chosen in Settings > This browser > Region,
  so every person can have their own. The names on the printers' screens, the maker's error texts and what you type stay as they are.
- Formats, also kept in each browser: 24- or 12-hour clock, order of the date, grams and kilograms or ounces and pounds. Weights are still
  typed in grams and kilograms.
- Prints sent straight from a slicer (Bambu Studio, OrcaSlicer, Creality Print) or started at the printer now count their filament too: the farm reads
  grams and time from the end of the print file on the printer, and the slots from what the printer says. They count in the filament stock, spools
  with a chip, wear and reports like prints sent by the farm. Prints of this kind made before stay without grams.
- A print that began while the farm server was off is recorded from when it really began (worked out from the time left on the printer, a few
  minutes off), with its filament. A print that ended while the server was off keeps its filament also when another print is running by then.
- A spool is no longer marked used up when the printer reports a runout but the slot never got empty (seen on an H2S at a colour change).

## [1.3.0] - 2026-12-28

- Themes: Settings > This browser > Appearance. Light, Paper (warm light), Dark (as before) and Black (high contrast). One theme always, a day and a
  night theme that change at the times you set or at the real sunrise and sunset, or as the computer or phone is set. Kept in each browser, so the phone at the printers and the
  office can differ. The wall monitor follows the theme of the browser it is open in; its "Theme" button leads to the choice.
- Themes with a picture behind the page, each for day and night: Spring, Summer, Autumn, Winter, Hearts, Gears and cars. A tick makes the
  season change by itself. Panels stay plain, state colours mean the same as in every theme.
- Holiday themes, day and night: Halloween, Christmas, New Year, Easter. Each can be switched on to take the place of the chosen theme on its days (the days can
  be changed, Easter is worked out for every year), or be chosen like any other.
- Settings > This browser > Region: the place for sunrise and sunset (the city of the device's time zone, another city or coordinates; worked out in the
  browser, nothing is asked from the internet), and whether seasons begin on the 1st of the month or at the equinoxes and solstices.
- Reports are printed and saved as PDF in the light colours, whatever theme is on.

## [1.2.4] - 2026-12-28

- Purchases and filament counts: type the colour name on the box ("Sunflower Yellow", "Cocoa Brown") and the colour is set by itself. The farm knows about
  8900 names, 3700 of them from filament makers (Open Filament Database, SpoolmanDB); a name you used before gets the colour you gave it.
  A name it does not know is said so, and the line is not saved without a colour; new lines were white before.
- New colour picker in place of the browser's own: search by name, HEX (paste with or without #), RGB, colour field, your own colours and the usual
  filament colours, and the usual name of a picked colour. Also in a slot's filament choice and in leftovers mode.
- Filament stock: "Write off" for spools without a chip, by material and colour: all that is counted as left (the spool is empty, the count was off) or a part
  (thrown away). A colour written off whole leaves the list and the pickers until it is bought or counted again; prints of it meanwhile (old ends)
  do not take the stock below zero. Write-offs are listed and can be taken back.
- Purchases: a pack sold as "Yellow/Green/Beige" can be split into one line for each colour.

## [1.2.3] - 2026-12-27

- Queue, colours chosen at start: two colours of the file are no longer proposed from two spools of one colour, whether the printer
  links them or they just look the same. A colour that is loaded keeps its own spool, the others get a different one. When only
  one colour is loaded the farm says so and leaves the choice open; slots chosen by hand can still be started.
- Queue, colours chosen at start: when you pick a spool for one colour, the other colour of a two-colour file moves to the spool that stands out most
  against it (with two spools loaded they simply swap). In a file of more colours only a colour left on the same spool moves. A colour you picked
  yourself stays where it is.

## [1.2.2] - 2026-12-26

- A slot no longer keeps the filament of a spool that is gone. An AMS or a Creality CFS remembers it and gives it to the next spool without a chip,
  also after the printer was off. When a spool ran out, was gone when the printer came on, or was out of the slot for 10 seconds, the farm has the printer forget it
  once the next spool is in and the printer is free: the slot is then unknown until somebody says what is in it. Until then it is
  shown as not confirmed. A spool with a chip, a slot already named and a spool put back at once are left alone.
- A question about a spool put in during a print stays open when the farm server is restarted; it was closed as "the same" before.
- Leftovers mode: at its end no slot keeps the made-up colour, also a spool that nobody named and one put in later.

## [1.2.1] - 2026-12-25

- Filament counted by spool, for spools with a chip: Manager > Spools shows where each is, how many grams are left and what
  was printed from it. A new spool holds what its chip says and the farm takes off what the prints use, in any printer; the rough
  numbers of the AMS are only shown to compare. When the AMS goes on with the next spool during a print, the grams are split between the two. In a Creality CFS, which cannot read these chips,
  pick the spool from the list of known ones.
- When a printer reports that a spool ran out, the farm marks it empty and compares its count with what was on the spool; after
  three spools the count is corrected by it. A spool thrown away before its end can be written off. A table shows the grams
  counted against the label for every spool that ended. For spools without a chip the filament stock shows how many ran out.
- Leftovers mode (Operator > Leftovers): the ends of many spools of one material go into one print, whatever their colours. The
  farm tells the printer one colour for all slots, so that it goes on from one spool to the next, and counts each
  spool as what it really is; chips can stay on the spools. More spools can be planned in order: the page says
  which one goes into which slot, and which slots to leave empty so that the order is kept. "Any leftover" is not taken off the stock.
- Creality K2: the farm sees a spool that ran out in the CFS. It says so at once, while the print still goes on with the filament
  left in the tube, and again when the printer stops for it, with the slot and the filament to put in. When a new spool is in
  that slot for 15 seconds the farm resumes the print itself; if that does not work within 5 minutes it calls the operator
  and does not try again. A pause made by a person or for another error is left alone.
- Creality K2: errors the printer sends with a code are shown like those of a Bambu printer. While the printer heats and feeds the
  filament after a pause, the pages say "resuming" and offer no second Resume.
- Slots show a badge for spools with a chip, and the grams left by the farm's count. The check before a print uses that count.
- Printer page, project page, Manager tabs and reports: the blocks can be arranged ("Arrange"): drag them into another order and
  make them one, two or three columns wide. Every block can be closed and opened by the arrow at its title. Each page has one
  layout, the same in all browsers, for all printers and all projects. Blocks take the whole height of their row.
- Printer page: events come in pages like the print jobs, back to the first one.
- Operator downtime report: a period without waits no longer leaves the page at "Loading...".

## [1.2.0] - 2026-12-24

- Series: several products together on one plate. Every product is a slicer project of its own with one finished product; the
  farm puts them on a common plate in the shares needed, so that all are ready at about the same time. The last plates take only
  what is still missing of each. At "Bed is clear" the good ones are counted per product. "Separate" in the form
  keeps one product per plate as before. The projects must be made for the same printer, in the same slicer, with the same
  layer height and nozzle; when they differ in a setting of the whole plate, the farm says in which. Products whose
  colours do not fit into the slots of one printer go on separate plates.

- Planner for series. Settings > Print queue has the working hours of the farm by day of the week (with a break, days off): the
  queue then plans no new plate for the time nobody is there, and picks how many products go on each plate so
  that the printers work through the night and the weekend and are done when somebody comes back.
- Series: "Ready by". The table of choices and the series show how many products will be ready by that time; when tasks earlier in the
  queue are in the way, the farm says so and offers to put the series first. It never changes the order itself.
- Series: "No printing in the quiet hours" (22:00-07:00, set in Settings > Print queue): only plates that end before
  the quiet hours are offered.

## [1.1.1] - 2026-12-23

- Production page: a series makes one or more products in numbers. It has a name, its products (a variant, how many good
  ones, how many come from one plate, the filament rule) and, if wanted, the only printers it may use. The page shows how
  many good ones are done, the number can be changed at any time, and a series can be paused and repeated. Its plates are
  started in the queue as before. The form of the Queue page no longer asks for serial printing; serial tasks made
  before became series of their own.
- Automatic layout in a series: the slicer project holds one product, and the farm finds how many of them fit on the
  plate of each printer model and lays them out itself when a print starts. Before that a table compares the choices (1, 2, ...
  a full plate): when all would be ready, how many plates to start, the longest print. For projects with one plate,
  printed layer by layer; the last plate takes only as many as are still missing; on the H2D only the part of the bed both nozzles reach is used.
- Series: a spare in percent for products expected to come out bad; that many more are printed at once.
- Printing a project downloaded with photos of the model inside: the photos are no longer sent to the Bambu printer, and the plate
  picture is the file's cover, as in the files Bambu Studio sends (an H2S showed a placeholder instead of a picture for such a print).
- Spools with a Bambu chip: "Read chip" in a slot (printer page) has the AMS read the chip. The farm also asks for it by itself
  after a printer was switched on and after a print during which a spool was put in, as the AMS does not notice a swapped spool
  then (Settings > Slicers and presets turns that off).

## [1.1.0] - 2026-12-23

- Serial printing: a queue task can ask for finished products instead of sets ("10 products, 4 from one plate"). The queue plans
  as many prints as needed over the printers (each may take a different number) and tells how many come out
  extra. Whoever clears the bed says how many products are good (all by default); missing ones are printed again. A bad
  one found later is taken off its print with "bad one?".
- Camera: closing the live view now ends its stream. Before, Firefox went on loading it unseen until the page took
  gigabytes of memory and stopped answering.
- The photo on the last layer is no longer taken at the start of a print when the printer still reports the last layer
  of the print before (the same plate printed again).
- Queue: a print that ended within moments of its start could stay listed as "sending" for five minutes next to its
  finished plate, and the Queue page then showed no tasks.
- Wall monitor: the lines at the top (stopped prints, finished plates) show the printer's number and name at once.
  Before, they could show an internal id for the first seconds after opening, and the model instead of the name.
- Flushing volumes follow the spools: when a print takes a filament from a spool of another colour (colour rule
  "manual" or a close colour), the spool's colour goes into the project and Bambu Studio's flushing volumes for it
  are worked out again (its measured tables and formula). Before, a white filament printed black and a black one
  printed white kept the short white-to-black flush before the white, and the white came out grey.
- A project switched to another Bambu Lab printer model (an H2S project on the A2L or H2D) gets its flushing volumes
  worked out for the nozzle of that model instead of keeping the old model's; switched slicings are made again once.
- Service by usage: the owner names service jobs per printer (every N print hours, kg of filament or days, whichever
  comes first; deadlines are soft). Manager > Service lists jobs and parts with limits on every printer, the most due
  first; the manager ticks what to do and gives it to the operator for a day (the whole farm on one day, or one
  printer a day). From that day the operator page shows a service card and the printer takes no print until
  "Service finished"; ticked jobs are recorded done, ticked parts replaced.
- Consumables: PTFE tubes per AMS slot ("Tube changed" on the printer page counts the slot from zero, keeping the
  limit) and any parts the owner names (wiper, grease, filter...) with limits in hours or kilograms and a purchase
  line. Manager > Consumables lists them all, the most worn first, and how long they last.
- Nozzle wear by material: filaments that wear a nozzle faster (default: Glow and CF, 3 times) count several times
  toward its kilogram limit; the list is set in Manager > Nozzles and the whole history is counted again.
- Printer page: filament fed through each slot (since its tube was changed). "Call operator" puts spools into the
  least worn of alike slots.
- Queue: "Call operator" next to a free printer that lacks only filament for the plate. The operator page gets a
  big card: which spool (material and the stock colour) goes into which slot, empty slots first, and what comes out.
  "Spools are in" names the slots on the printer; the card goes away by itself when the printer starts a print.
- A copy found bad after it left the bed (also long after) can be marked: in the queue ("bad one?" on a plate,
  "Found a bad one" on a finished task) the farm lists the prints of that plate with the printer, the time and the
  photo at the last layer, to pick the one it came from, or "don't know which printer" (the plate counts one good
  print less, no printer is charged). On a printer's print history: "came out bad?". "Print it again" puts the
  plate back into the queue; a mark made by mistake can be undone. The Failures report counts these marks.
- Three new reports (Manager > Reports): "Operator downtime" (how long printers stood with a finished print on the
  bed, by printer, hour of the day and day of the week, the longest waits), "Failures" (failed, stopped and bad
  prints by printer, material, product and reason, with the filament and time they cost; prints stopped before
  printing are counted apart) and "Slicer accuracy" (real print time and, where the printer measures it, filament
  against the slicer's figures, by printer and model).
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

[1.5.4]: https://github.com/kuzubov/farmchestra/releases/tag/v1.5.4
[1.5.3]: https://github.com/kuzubov/farmchestra/releases/tag/v1.5.3
[1.5.2]: https://github.com/kuzubov/farmchestra/releases/tag/v1.5.2
[1.5.1]: https://github.com/kuzubov/farmchestra/releases/tag/v1.5.1
[1.5.0]: https://github.com/kuzubov/farmchestra/releases/tag/v1.5.0
[1.4.0]: https://github.com/kuzubov/farmchestra/releases/tag/v1.4.0
[1.3.0]: https://github.com/kuzubov/farmchestra/releases/tag/v1.3.0
[1.2.4]: https://github.com/kuzubov/farmchestra/releases/tag/v1.2.4
[1.2.3]: https://github.com/kuzubov/farmchestra/releases/tag/v1.2.3
[1.2.2]: https://github.com/kuzubov/farmchestra/releases/tag/v1.2.2
[1.2.1]: https://github.com/kuzubov/farmchestra/releases/tag/v1.2.1
[1.2.0]: https://github.com/kuzubov/farmchestra/releases/tag/v1.2.0
[1.1.1]: https://github.com/kuzubov/farmchestra/releases/tag/v1.1.1
[1.1.0]: https://github.com/kuzubov/farmchestra/releases/tag/v1.1.0
[1.0.0]: https://github.com/kuzubov/farmchestra/releases/tag/v1.0.0
