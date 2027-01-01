# HTTP API

Every client of Farmchestra (operator page, wall monitor, phone, other programs) uses this API on the
farm server (default `http://<server>:8080`). It is plain HTTP + JSON on the local network.


| Endpoint | Description |
|---|---|
| `GET /api/printers` | live status of all printers |
| `GET /api/printers/{id}` | live status of one printer |
| `POST /api/printers` | add by hand: `{"brand": "bambu" or "klipper", "host", "access_code", "label", "name"}`; checks the printer answers (and accepts the code) first |
| `DELETE /api/printers/{id}` | remove from the farm (nothing is changed on the printer; jobs and media stay) |
| `POST /api/discovery/scan` | find printers on the network; entries already in the farm carry `printer_id` and `label` |
| `POST /api/discovery/code` | `{"code", "host"}`: try a Bambu access code on that printer, then on every other new one; adds those that accept it |
| `PATCH /api/printers/{id}` | change `label` and/or `name` (label must be unique) |
| `POST /api/printers/{id}/command` | `{"action": "..."}` with `pause`, `resume`, `stop`, `light_on`, `light_off`, `identify` (blink / move the bed); 200 = confirmed by the printer, 202 = sent but not confirmed, 409 = rejected, 503 = offline |
| `POST /api/printers/{id}/slots` | `{"unit", "slot", "profile_id", "color": "RRGGBB"}` (`RRGGBB80` = see-through, as in every filament colour of the API): tell a Bambu printer what an AMS slot without a tag holds; 200 = confirmed, 202 = sent but not confirmed, 409 = empty slot / tagged spool / rejected |
| `GET /api/filaments` | Bambu Studio system filaments: `id` (e.g. GFA19), `name`, `type`, `nozzle_min`, `nozzle_max` |
| `GET /api/operator` | Operator tasks, most urgent first (`stopped`, `error`, `bed`, `spool`, `load`), and spool questions closed in the last 24 h. A print stopped for a runout that the farm resumes itself has `auto`: `{"state": "wait" / "soon" / "resuming" / "failed", "note"}` |
| `POST /api/operator/asks/{id}/answer` | What a spool is: `{"same":true}` or `{"profile_id","color"}` / `{"type","color"}`; an idle Bambu printer gets the slot set |
| `POST /api/operator/errors/hide` | `{"printer_id", "code"}`: hide an error the printer keeps reporting although nothing is to be done (operator page "Hide"); it shows again once the printer has not reported it for 2 min and then does |
| `POST /api/operator/loads` | `{"printer_id", "task_id", "task_name", "plate", "items": [{"unit", "slot", "slot_name", "material", "color", "color_name", "out", "grams"}]}`: calls the operator to a printer to put spools in (a card on the operator page; one per printer, a new one replaces the old; closed when the printer starts a print). `DELETE /api/operator/loads/{id}` closes it |
| `GET /api/events?printer=<id>&limit=<n>` | stored events, newest first; with `&offset=<n>` a page of them without the errors the farm ignores, `X-Total-Count` = how many in all |
| `GET`, `PUT /api/layouts/{page}` | how the blocks of a page are arranged, the same for all printers or projects: `[{"id", "width": 1 to 3, "closed"}]` in their order; empty = the page's own layout. Pages: `printer`, `project`, `stock`, `spools`, `plates`, `nozzles`, `consumables`, `service`, `report-month`, `report-filament`, `report-calendar`, `report-downtime`, `report-failures`, `report-estimates` |
| `GET /api/printers/{id}/files?dir=/` | list one storage folder (folder sizes are totals) |
| `POST /api/printers/{id}/files/delete` | `{"paths": [...]}`, returns deleted count and rejected files |
| `POST /api/printers/{id}/storage/scan` | rescan storage now; the result is also in the printer status |
| `POST /api/printers/{id}/files/archive` | `{"paths": [...]}`: download to the server, then delete (background, progress in `storage_task`) |
| `PUT /api/printers/{id}/recording` | `{"mode": "off" or "once" or "always"}` camera recording policy |
| `GET /api/jobs?printer=<id>&limit=<n>` | print jobs with cleanup notes and their media |
| `GET /api/media?printer=<id>&unlinked=1` | media files (unlinked = moved by hand, not tied to a job) |
| `GET /media/{id}` | the media file itself (`?download=1` to save) |
| `GET /api/hms/catalog` | error code catalog in use: version, number of codes, source ("imported" or "" when none yet), download address; `creality`: the same for Creality's texts (`date`, `codes`, `download_url`) |
| `POST /api/hms/catalog/download?of=bambu\|creality` | the server downloads the error texts of that maker (its only use of the internet, only on this request): `{"updated", "catalog"}`; 502 when it did not work |
| `POST /api/hms/catalog` | import a catalog file (body: Bambu's JSON, or gzipped; or the script with Creality's table); 409 when not newer |
| `GET /api/hms/rules` | farm-wide error code rules |
| `PUT /api/hms/rules/{code}` | `{"level": "critical" or "warning" or "info" or "ignore", "note": "..."}` |
| `DELETE /api/hms/rules/{code}` | back to the default level |
| `GET /api/discovered` | Bambu printers announced on the network (configured or not) |
| `GET /api/projects` | project catalog: projects with preview file id, file counts by kind, printer models with a print file; `delete_at`: when a one-off product is deleted by the farm (left out while a task of it is open), also in `GET /api/projects/{id}` |
| `GET /api/projects/tags` | tags in use with counts |
| `POST /api/projects` | `{"name", "kind", "tags", "notes", "allow", "deny"}`: new project (allowed on all printers by default) |
| `GET /api/projects/{id}` | project, its files (folder re-read first) and target printers with `ready` |
| `PATCH /api/projects/{id}` | change any of name (renames the folder), kind, archived, notes, tags, allow, deny |
| `DELETE /api/projects/{id}` | delete the project with its folder |
| `POST /api/projects/{id}/files` | multipart upload (field `files`), `?replace=1` overwrites files of the same name, `?variant=` puts slicer projects into a variant; G-code is refused |
| `POST /api/projects/{id}/variants` | `{"name"}`: new variant (a sub-folder of slicer/) |
| `PUT /api/projects/{id}/variants/{name}` | `{"name"}`: rename a variant |
| `DELETE /api/projects/{id}/variants/{name}` | delete a variant with its files (refused while one of them is printing) |
| `GET /api/categories` | product categories in their order, with product counts |
| `POST /api/categories` | `{"name"}`: new category |
| `PUT /api/categories/{id}` | `{"name"}`: rename |
| `DELETE /api/categories/{id}` | delete; its products are left without a category |
| `PUT /api/categories/order` | `{"ids": [...]}`: order of the categories |
| `GET /api/projects/{id}/files/{fid}` | the file (`?download=1` to save); `/thumb` its preview |
| `DELETE /api/projects/{id}/files/{fid}` | delete one file |
| `POST /api/projects/{id}/open` | `{"file_id"}`: open the folder, or a 3MF/model file with its program, on the server computer |
| `POST /api/projects/{id}/files/{fid}/slice` | slice a slicer project again for the estimate |
| `POST /api/projects/{id}/files/{fid}/fix` | `{"fixes": ["tower", "mesh", "wall_angle"]}` (left out = all offered): repair a slicer project in the background and save it in the project. What is wrong is in the file's `slice.findings` (`code`, `level` `error` or `warning`, `text`, and `fix`, `fix_text` when the farm can repair it), also as `slice` of a queue task with its `file`; `slice.fixing` while it works, `slice.fix_error` when the file was not changed. 409 when there is nothing to repair or the file is being sliced |
| `POST /api/printers/{id}/errors/{code}/checked` | a person looked at the printer after this error and found it fit: it stops the farm no more until the printer reports it anew (409: not reported now, or the printer is busy) |
| `POST /api/printers/{id}/bed-clear` | `{"reason", "rejected", "good"}`: the print was taken off the bed (a stopped print needs the reason; `rejected`: it finished but came out bad; `good`: how many pieces of a serial print are good, left out = all of a finished one, none of a stopped one; when `bed_job.kinds` lists several products, `"kinds": [n, ...]` instead: the good ones of each). An H2S or H2D first looks at its bed (about 30 s, the head and the bed move); 409 with `"code": "bed_not_clear"` when it sees something, `"bed_unknown"` when the check did not work; `"force": true` = a person looked, no check. `"rejected": true` with `"parts": [key, ...]`: only these things on the plate are bad (see `GET /api/jobs/{id}/parts`), the queue prints them again |
| `GET /api/plates` | build plate types (id, name, slicer name, Bambu key, marker codes) |
| `PUT /api/printers/{id}/plate` | `{"plate"}`: the plate type on the printer, set by hand (`""` = unknown); or `{"unit", "side"}`: which of the farm's plates and its side (`unit` -1 = the type stays, which plate not known) |
| `GET /api/plate-units` | the farm's plates with what each printed (`use`: total and per side), where each is now, and `life`: averages of thrown away plates per type |
| `POST /api/plate-units` | `{"type", "name", "sides", "home_printer", "mark", "note", "purchase_item_id"}`: add a plate (`purchase_item_id`: the purchase line of kind `plate` it came from, 0 = not said) |
| `PUT /api/plate-units/{id}` | the same fields (type stays): edit |
| `POST /api/plate-units/{id}/retire` | `{"reason"}`: thrown away; `/restore` back in use |
| `DELETE /api/plate-units/{id}` | remove a plate entered by mistake (only with no prints) |
| `GET /api/nozzles`, `GET /api/printers/{id}/nozzles` | the nozzles of all printers or of one (installed first) with their work: prints, print seconds, grams, metres |
| `POST /api/printers/{id}/nozzles` | `{"extruder", "diameter", "type", "note", "limit_h", "limit_kg", "installed_at", "purchase_item_id"}`: a nozzle put on (the one there before is taken off) |
| `PUT /api/nozzles/{id}` | the same fields but extruder and installed_at: edit; `POST /api/nozzles/{id}/remove`: taken off |
| `GET /api/nozzles/wear-rules` | the filaments that wear nozzles faster: `[{"match", "factor"}]`; their grams count `factor` times toward the kilogram limit (`wear_g` of a nozzle). Default: Glow x3, CF x3. `PUT` replaces the list |
| `GET /api/consumables`, `GET /api/printers/{id}/consumables` | the parts that wear (PTFE tubes of AMS slots: `on_slot`, `unit`, `slot`; parts the owner names) with their work since put on: `prints`, `print_s`, `used_g` (a slot part: only the prints through its slot) |
| `POST /api/printers/{id}/consumables` | `{"name", "on_slot", "unit", "slot", "note", "limit_h", "limit_kg", "installed_at", "purchase_item_id"}`: a part put on; the one of the same name (and slot) is taken off, its limits carried over when none are given. Slot tubes are named `PTFE tube` |
| `PUT /api/consumables/{id}` | name, note, limits, purchase line; `POST /api/consumables/{id}/remove` takes it off; `DELETE` forgets a record made by mistake |
| `GET /api/service/jobs`, `GET /api/printers/{id}/service-jobs` | the service jobs the owner names, with `every_h`, `every_kg`, `every_days` and the work since last done (`from`, `prints`, `print_s`, `used_g`, `days`); `due` = share of the interval used (1 = due); `done` = latest records; `order_id` = open service holding it |
| `POST /api/printers/{id}/service-jobs` | `{"name", "note", "every_h", "every_kg", "every_days", "since"}` (since = last done, default now); `PUT /api/service/jobs/{id}` changes it; `DELETE` forgets it |
| `POST /api/service/jobs/{id}/done` | `{"at", "note"}` (both optional): the job done now or at a past time; `DELETE /api/service/done/{id}` forgets such a record |
| `GET /api/service/orders?days=30` | `{"orders", "today"}`: open services and the ones finished in the last days; each is one printer, a `day` (YYYY-MM-DD) and `items` (`kind` job or part, `done_at` when ticked) |
| `POST /api/service/orders` | `{"orders": [{"printer_id", "day", "note", "jobs": [ids], "parts": [consumable ids]}]}`: services for the operator. From its day until finished the printer takes no print (queue and sends answer 409) and the operator page shows a service card |
| `PUT /api/service/orders/{id}` | `{"day", "note"}`: move an open service; `DELETE` cancels it; `POST /api/service/orders/{id}/finish` closes it: ticked jobs are recorded done, ticked parts replaced (same name and limits) |
| `POST /api/service/items/{id}/done` | tick one thing of an open service done; `DELETE` unticks it |
| `POST /api/printers/{id}/plate/check` | the printer reads its plate marker (Bambu H2; homes first when needed), camera as backup; an error of the printer during the check ends it |
| `PUT /api/jobs/{id}/stop-reason` | `{"reason"}`: why the print was stopped |
| `PUT /api/jobs/{id}/good` | `{"good"}`, or `{"kinds": [n, ...]}` for a print of several products: how many pieces of an ended serial print are good (0 to the pieces on its plate); the task is corrected by the difference |
| `POST /api/jobs/{id}/bad` | `{"reason", "reprint"}`: a finished print found bad afterwards (also long after); `reprint` takes a queue print back from its task plate, so the plate is printed again. `DELETE` takes the mark back (a mistake). With `"parts": [key, ...]` only these things on the plate are bad: the print stays good, and `reprint` adds a plate to the task that prints only them |
| `GET /api/jobs/{id}/parts` | the things on the plate of a finished print: `parts` (`key`, `label` for people, `share` of the material, `rows`: the shape from above as runs of 1 mm cells, three numbers each: row from the front, first and last column from the left), `bed_w`, `bed_h`, `bad` (marked before); `can` false with `why` when they cannot be marked one by one, `reprint` false when the task is gone, `replaced` true when another slicer project took the place of the printed one since |
| `DELETE /api/bad-parts/{id}` | takes back a bad mark of some things of a print (`bad_parts` of the print) |
| `GET /api/groups` | printer groups: `all`, `model:<model>` (automatic), then user groups `grp-...` |
| `POST /api/groups` | `{"name", "printer_ids"}`: create a user group |
| `PUT /api/groups/{id}` | `{"name", "printer_ids"}`: replace a user group |
| `DELETE /api/groups/{id}` | delete a user group (the printers stay) |
| `GET /api/server/storage` | data folder: paths, sizes per part, free space, outcome of the last move |
| `POST /api/server/storage/check` | `{"path"}`: can the data folder move there (absolute, new or empty folder) |
| `POST /api/server/storage/move` | `{"path"}`: move the data folder there; the server restarts by itself |
| `GET /api/server/folders?path=` | sub-folders of a server folder, for the folder picker (empty path = disks) |
| `GET /api/server/backups` | backup settings, next scheduled copy, last result, copies in the folder |
| `PUT /api/server/backups/settings` | `{"enabled", "time": "HH:MM", "keep"}`: backup schedule and copies to keep |
| `POST /api/server/backups` | make a database copy now |
| `GET /api/server/health` | `{"ok", "version"}`: the server is up |
| `POST /api/server/stop` | stop the server cleanly; accepted only from the server computer itself |
| `GET /api/printers/{id}/camera/snapshot` | one JPEG from the printer's camera |
| `GET /api/printers/{id}/camera/live` | live camera view as MJPEG (`multipart/x-mixed-replace`) until the client closes it |
| `GET /api/queue` | tasks in queue order (plates: needed, done, printing, left) with the printers each may go to, free ones checked per plate |
| `POST /api/queue/tasks` | `{"project_id", "variant", "sets", "colors": "file"\|"manual"\|"same"\|"one", "name", "notes", "night"}`: new task (`night` true: the long plates are proposed to start in the night window, the short ones in the day; a task carries `color_set`: the colours fixed under "same" or "one", by filament number). With `"pieces"` it makes a series of one row (see `POST /api/series`): `"pieces"` (good pieces asked for) instead of `sets`, and `"per_plate": {"<plate>": {"<printer model of the slicer project>": n}}`, the pieces one print gives (left out = the objects on the plate); `copies`, `done`, `printing`, `left` of its plates count pieces |
| `GET /api/series` | the series (Production page), newest first: `name`, `notes`, `status` (`active`, `paused`, `done`, `empty`) and `rows`, their queue tasks |
| `POST /api/series` | `{"name", "notes", "only_printers": [ids], "rows": [{"project_id", "variant", "pieces", "per_plate", "colors", "auto_copies", "spare"}]}`: new series, `auto_copies` > 0: the farm lays out at most this many copies of the project on a plate (`per_plate` is then the pieces of one copy); `spare`: percent expected bad, 0 to 50, every row a serial task at the end of the queue (nothing is saved when a row cannot be printed; `only_printers` left out = any printer the product may go to). `"due_at": "2026-12-31T17:00:00+01:00"`: when all should be ready; `"quiet": true`: no printing in the quiet hours (see `/api/queue/hours`). `"mix": true` with two or more rows: the products share plates. Each project must hold one product; `per_plate` and `auto_copies` are not used. The rows become one task whose `kinds` list `name`, `project_id`, `variant`, `pieces`, `done`, `printing`, `left` (more tasks when the colours do not fit into the slots of one printer). 409 when the projects cannot share a plate |
| `POST /api/series/forecast` | `{"project_id", "variant", "pieces", "per_plate", "spare", "only_printers", "due_at", "quiet", "before"}`: how many copies fit on the plate of each printer model (`models`) and when the row would be done with 1, 2, ... copies on a plate (`options`: `copies`, `time_s`, `prints`, `longest_s`, `printers`, and with a due time `by_due`, the pieces ready by then); it is counted after what the queue will print (`busy`: `label` and `until` of the printers it holds) and after `before`, the rows above it in the form (same fields, with the chosen `copies`); `first_at` of an option is when it would be done as the first in the queue, given when that is earlier; `state` is `working` while the farm finds it out (ask again), `done` or `cannot` with `error` |
| `GET /api/series/scrap?project=1&variant=` | how the last 20 series prints of the product went: `prints`, `pieces`, `bad`, and `spare`, the percent to make more (given from 3 prints and 10 pieces on) |
| `PUT /api/series/{id}` | `{"name", "notes", "status": "active"\|"paused", "due_at", "quiet"}`: rename, pause, resume, change the due time (`""` = none) or the quiet hours rule (left out = as before). In `GET /api/queue` its tasks carry `due_at`, `quiet` and `due`: `ready` of `of` pieces by then, and `first`, how many if the task were first in the queue (only when that is more) |
| `DELETE /api/series/{id}` | remove a series and its queue tasks (409 while one is printing) |
| `GET /api/queue/per-plate?project=&variant=` | the `per_plate` of the newest serial task of the variant |
| `PUT /api/queue/tasks/{id}` | `{"name", "notes", "colors", "status": "active"\|"paused", "reset_colors", "night", "per_plate"}` (reset_colors: forget the colours fixed under "same"; night left out keeps it) |
| `GET /api/queue/hours`, `PUT /api/queue/hours` | `{"work": {"days": [[{"from": "08:00", "to": "12:00"}, {"from": "13:00", "to": "18:00"}], ...]} or null, "quiet": {"from": "22:00", "to": "07:00"}}`: when somebody is at the printers, seven days from Monday (an empty list = nobody, null = always there), and the quiet hours for series marked `quiet`; also in `GET /api/queue` as `hours` |
| `GET /api/queue/night`, `PUT /api/queue/night` | `{"from": "18:00", "to": "07:00"}`: the night window (local time, may run over midnight) for tasks marked `night`; also in `GET /api/queue` as `night` |
| `DELETE /api/queue/tasks/{id}` | remove a task (409 while its plates are printing) |
| `PUT /api/queue/tasks/{id}/plates/{plate}` | `{"copies", "done", "reason"}`: correct the counts of a plate by hand (recorded; `manual_done` of the plate = done set by hand) |
| `GET /api/queue/tasks/{id}/plate_edits` | the changes made by hand to the plate counts of a task: when, from, to, reason |
| `PUT /api/queue/tasks/{id}/kinds/{kind}` | `{"pieces"}`: how many good products of a kind (0: no more of it) a task with several `kinds` makes |
| `GET /api/queue/tasks/{id}/plates/{plate}/prints` | the finished prints of a task plate, newest first: printer, when, the last-layer photo and sliced picture, a bad mark (to find which print a bad copy came from) |
| `GET /api/queue/tasks/{id}/labels` | `{"13": ["T", "X"], ...}`: the names of the things on every plate of a task. A plate with `of` (numbered 1013, 2013, ...) prints only its `parts` of plate `of` again |
| `PUT /api/queue/order` | `{"ids"}`: these tasks first, in this order |
| `GET /api/manage/purchases` | orders of filament, nozzles, build plates, parts: date, shop, link, bundle, price, currency, items (an item's `used`: plates or nozzles recorded from it) |
| `POST /api/manage/purchases`, `PUT /api/manage/purchases/{id}`, `DELETE ...` | add, replace, remove an order (on replace, items sent with their `id` keep it, so plates and nozzles stay linked; a line taken out is unlinked) |
| `GET /api/manage/stock` | filament left by material and colour (last shelf count or first purchase, plus purchases, minus prints since), filament printed that is in no line, the counts made; `ran_out`: spools of a line the printers used up since, `max_g`: what can be left at most if they were all bought here (-1 = not known) |
| `DELETE /api/printers/{id}/slots/pending?unit=&slot=` | forget a slot setting kept for after the print |
| `POST /api/printers/{id}/slots/read` | `{"unit", "slot"}`: have a Bambu AMS read the chip of the spool; answers after up to half a minute with the slot as it is then (`tray`, `rfid` = a chip was found); 409 = busy, empty, or filament loaded in the head |
| `GET /api/spools` | the spools with a chip: where each is (`here`: in that slot now), `left_g` by the farm's count (null = not known), what the count started from (`start_g`, `start_src`: `full` = new, by the chip, `guess` = the same, but an AMS measured much less, `person`, `printer`), `used_g`, what an AMS measured last (`printer_g`), `emptied_at`, the comparison at its end (`runout`); `factor`: the correction learned from used up spools; `runouts`: all spools that ended, also those without a chip (`by_person`: written off, `over_g` left on it) |
| `GET /api/spools/{uuid}/uses` | the prints made from a spool, with the grams of each |
| `PATCH /api/spools/{uuid}` | `{"left_g", "note", "empty", "over_g", "new"}`, each optional: the filament on it now (the count starts anew), a note, written off or not, what was left on it then, "it was new" |
| `PUT /api/printers/{id}/slots/spool` | `{"unit", "slot", "ext_id", "spool"}`: which known spool is in a slot whose printer does not read its chip; `""` takes it back; 409 = empty slot, the chip was read, or the spool is in another slot |
| `GET /api/leftovers` | Printers in leftovers mode: what is really in each slot (`filament`), its `state` (feeding / waiting / empty), the spool to `put` in now, `hold` = leave empty for now, `ask` = a person has to say what was put in; `next` = the plan |
| `POST /api/printers/{id}/leftovers` | Turns the mode on: `{"type", "color", "profile_id", "slots": [{"unit", "slot", "filament"}], "next": [filament]}`; `color` is what the printer is told of every slot, a filament is `{"type", "color", "name", "spool"}` with color `-` for a leftover not taken off the stock; slots whose chip was read need no filament; 409 = the printer is printing |
| `PATCH /api/printers/{id}/leftovers` | `{"next": [...]}` replaces the plan, `{"slot": {"unit", "slot", "filament"}}` corrects what is in a slot |
| `DELETE /api/printers/{id}/leftovers` | Turns the mode off; the slots get their real filament back when the printer is free |
| `GET`, `PUT /api/chips/auto` | `{"on"}`: whether the farm asks for the chips by itself after power-on and after a print with a new spool |
| `POST /api/manage/stock/cover` | `{"needs": [{"key", "material", "color", "g"}]}`: the stock lines the needs go to (matched as prints are counted) with the grams they take; `left_g` is here without what the prints running now take (`printing_g`); `color` "" = any colour |
| `POST /api/manage/stock/writeoffs` | `{"material", "color", "grams", "all", "reason", "note"}`: take filament of a stock line off the stock, `all` = whatever is counted as left; `reason` `empty` (used up, the count was off) or `thrown`; `DELETE /api/manage/stock/writeoffs/{id}` takes it back. The stock lists them in `writeoffs`, a line has `off_g`, and `done` when all was written off and none bought since |
| `POST /api/manage/stock/counts` | `{"material", "color", "color_name", "grams", "note"}`: filament of this material and colour on the shelf now; `DELETE /api/manage/stock/counts/{id}` |
| `GET /api/manage/report?month=YYYY-MM` | a month: tasks done, prints by outcome, print hours, utilization (hours printed of the month so far), filament, money spent; per printer; the last 12 months |
| `GET /api/manage/hours?days=N&from=YYYY-MM-DD` | the printers hour by hour (default 7 days ending today, at most 92): per printer and local hour the minutes printing, waiting for the operator (print ended, bed not cleared), off, unknown (farm server not running), not yet |
| `GET /api/manage/downtime?from&to` | waits for the operator (print ended, bed not cleared) in the period (days YYYY-MM-DD, both optional): per printer count, hours, median, longest, share of printing + waiting, how they ended; wait hours by hour of the day and weekday; the longest waits |
| `GET /api/manage/failures?from&to` | prints that ended in the period: bad ones (failed, canceled after printing started, finished and rejected) with filament and time lost, by printer, product, material, reason; prints stopped before printing apart; the bad prints, newest first |
| `GET /api/manage/estimates?from&to` | finished prints against the slicer: real time / slicer time (all, median, 10th-90th percentile), the printer's own print time where reported, measured filament / slicer grams; by printer and model; the prints |
| `POST /api/queue/start` | `{"printer_id", "task_id", "plate", "copies", "more", "timelapse", "slots": {"1": {"unit", "slot"}}}`: slice, send and start (slots: rules "manual", "same" and "one"; `copies`: at most this many copies on a plate the farm lays out, the plan proposes it as `copies` of the plate; 0 or left out = as many as fit and are needed; with `more` true it may be over what is missing, up to `max_copies` of the plate, to use a spool up; `copy_times` are the slicer's seconds for 1, 2, ... copies); 409 with the check result when it does not fit |
| `POST /api/queue/prepare` | same body as start: slice and draw only; answers `{"id", "result", "expires", "picture"}`. The print waits 10 min for its confirmation and holds the printer and the copy meanwhile (the queue page always goes this way) |
| `GET /api/queue/prepared/{id}/picture` | the prepared print drawn from its G-code (PNG 720x720, colours of the loaded spools) |
| `POST /api/queue/prepared/{id}/start` | send and start the prepared print (the printer is checked again: changed slots or state refuse it) |
| `POST /api/queue/prepared/{id}/cancel` | drop the prepared print: nothing is sent |
| `GET/PUT /api/print/screen-picture` | `{"source": "farm" \| "slicer"}`: who makes the picture printers show (farm = drawn in the loaded spool colours) |
| `GET /api/intake` | for sending programs: printer models, categories, catalog products with variants (API version 2) |
| `POST /api/intake` | multipart `meta` (JSON) + ONE `file` (3MF for any farm printer model) + `preview`: find or create category, product, variant; store the project (409 `exists` when the variant has one, unless `replace`: true or a product code); a one-off send is a new order unless its `order` number or a `replace` code names one; `lock_model`; answer lists every farm printer model (`own`, `switched`, `no` with the reason); optional queue task. Full contract: `internal/intake/pack/REFERENCE.md` |
| `PUT /api/projects/{id}/variant-settings?variant=` | `{"lock_model"}`: print the variant only on the model of its project |
| `GET /api/presets` | stored OrcaSlicer presets: summary, and per farm printer model the printer presets, process and filament counts, ready |
| `POST /api/presets` | `{"source", "slicer", "slicer_version", "presets": [{"type": "machine"\|"process"\|"filament", "name", "user", "config": {...}}]}` (plain or gzip): add or replace flattened presets (every setting, no `inherits`) |
| `DELETE /api/presets` | forget every preset |
| `GET`/`PUT /api/slicers` | installed slicers; `{"models": [{"model", "slicer": ""\|"bambu"\|"orca"}]}` which slicer slices each model's own projects |
| `GET /api/projects/{id}/summary` | what was printed of a product: per variant whole sets (one good print of every plate), prints, grams, hours; the one-off orders linked to it (also deleted ones) and the totals |
| `PUT /api/projects/{id}/parent` | `{"parent_id"}`: link a one-off order to a catalog product (0 = unlink) |
| `GET`/`PUT /api/intake/settings` | `{"keep_days"}`: one-off products are deleted this many days after their tasks are done |
| `GET /api/intake/pack.zip` | knowledge pack for a sending program's AI assistant (SKILL.md, REFERENCE.md, farm_intake.py) |
| `GET /ws` | WebSocket: `snapshot`, then `status` and `event` messages |
