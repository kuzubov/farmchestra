import { serverText } from './region.svelte';
import { say } from './lang';
import type { Action, BadParts, Candidate, CodeAttempt, FarmEvent, FileEntry, HMSRule, Job, Level, Media, Nozzle, OperatorOverview, PlateState, PlateType, PlateTypeLife, PlateUnit, PlateUnitView, SpoolAnswer, SpoolAsk, Status, StorageUsage, SystemFilament, Tray } from './types';
import { fmtKg } from './units';

export interface CommandResult {
  ok: boolean;
  confirmed?: boolean;
  message?: string;
  error?: string;
}

export async function call<T>(method: string, url: string, body?: unknown): Promise<T> {
  const r = await fetch(url, {
    method,
    headers: body ? { 'Content-Type': 'application/json' } : undefined,
    body: body ? JSON.stringify(body) : undefined,
  });
  const data = await r.json().catch(() => ({}));
  if (!r.ok) throw Object.assign(new Error(serverText(data.error) || `${r.status} ${r.statusText}`), { code: data.code as string | undefined });
  return data as T;
}

export function sendCommand(id: string, action: Action): Promise<CommandResult> {
  return call('POST', `/api/printers/${encodeURIComponent(id)}/command`, { action });
}

/** A person looked at a printer that reports this error: it is fit, the farm may send prints again. */
export function errorChecked(id: string, code: string): Promise<{ ok: boolean }> {
  return call('POST', `/api/printers/${encodeURIComponent(id)}/errors/${encodeURIComponent(code)}/checked`);
}

/** Confirms the bed is clear. rejected: the finished print came out bad (reason says why). A printer that can
    looks at its bed first (about half a minute); force: a person looked, it is not asked. */
export function bedClear(id: string, reason = '', rejected = false, good?: number, kinds?: number[], force = false, parts?: string[]): Promise<{ ok: boolean }> {
  return call('POST', `/api/printers/${encodeURIComponent(id)}/bed-clear`, { reason, rejected, good, kinds, force, parts });
}

/** Sets how many pieces of a serial print are good; the queue prints what is missing. */
export function setJobGood(job: number, good: number): Promise<{ ok: boolean }> {
  return call('PUT', `/api/jobs/${job}/good`, { good });
}

/** The same for a print of several kinds of product: the good ones of each. */
export function setJobKindsGood(job: number, kinds: number[]): Promise<{ ok: boolean }> {
  return call('PUT', `/api/jobs/${job}/good`, { kinds });
}

/** Pieces per plate: plate -> printer model of the slicer project -> pieces. */
export type PerPlate = Record<number, Record<string, number>>;

/** The pieces per plate the newest serial task of a variant used (empty: none yet). */
export function lastPerPlate(project: number, variant: string): Promise<PerPlate> {
  return call('GET', `/api/queue/per-plate?project=${project}&variant=${encodeURIComponent(variant)}`);
}

export interface NozzleInput {
  extruder?: number;
  diameter: number;
  type: string;
  note: string;
  limit_h: number;
  limit_kg: number;
  installed_at?: string; // RFC 3339; empty = now
  purchase_item_id?: number; // the purchase line it came from, 0 = not said
}

/** The nozzles of all printers (installed first), with their work. */
export function listAllNozzles(): Promise<Nozzle[]> {
  return call('GET', '/api/nozzles');
}

/** A part of a printer that wears: a PTFE tube of an AMS slot (on_slot) or a part the owner names. */
export interface Consumable {
  id: number;
  printer_id: string;
  name: string;
  on_slot?: boolean;
  unit: number;
  slot: number;
  note?: string;
  limit_h: number;
  limit_kg: number;
  installed_at: string;
  removed_at?: string;
  purchase_item_id?: number;
  prints: number;
  print_s: number;
  used_g: number;
}

export interface ConsumableInput {
  name: string;
  on_slot?: boolean;
  unit?: number;
  slot?: number;
  note?: string;
  limit_h?: number;
  limit_kg?: number;
  installed_at?: string;
  purchase_item_id?: number;
}

/** The name a slot's "tube changed" records. */
export const tubeName = 'PTFE tube';

export function listConsumables(printerID = ''): Promise<Consumable[]> {
  return call('GET', printerID ? `/api/printers/${encodeURIComponent(printerID)}/consumables` : '/api/consumables');
}

/** Records a part put on; the one of the same name (and slot) is taken off, its limits carried over when none are given. */
export function installConsumable(printerID: string, c: ConsumableInput): Promise<Consumable> {
  return call('POST', `/api/printers/${encodeURIComponent(printerID)}/consumables`, c);
}

export function updateConsumable(id: number, c: ConsumableInput): Promise<{ ok: boolean }> {
  return call('PUT', `/api/consumables/${id}`, c);
}

export function removeConsumable(id: number): Promise<{ ok: boolean }> {
  return call('POST', `/api/consumables/${id}/remove`);
}

export function deleteConsumable(id: number): Promise<{ ok: boolean }> {
  return call('DELETE', `/api/consumables/${id}`);
}

/** Share of the limit used, the larger of hours and kilograms (0 when no limit). */
export function consumableWear(c: { limit_h: number; limit_kg: number; print_s: number; used_g: number }): number {
  let w = 0;
  if (c.limit_h > 0) w = Math.max(w, c.print_s / 3600 / c.limit_h);
  if (c.limit_kg > 0) w = Math.max(w, c.used_g / 1000 / c.limit_kg);
  return w;
}

/** What is left to the limit, e.g. "120 h / 3.5 kg". */
export function consumableLeft(c: { limit_h: number; limit_kg: number; print_s: number; used_g: number }): string {
  const parts: string[] = [];
  if (c.limit_h > 0) parts.push(`${Math.max(0, Math.round(c.limit_h - c.print_s / 3600))} h`);
  if (c.limit_kg > 0) parts.push(`${fmtKg(Math.max(0, c.limit_kg * 1000 - c.used_g), 1)}`);
  return parts.join(' / ');
}

/** A piece of printer service the owner names; due after every_h print hours, every_kg kg or every_days days. */
export interface ServiceJob {
  id: number;
  printer_id: string;
  name: string;
  note?: string;
  every_h: number;
  every_kg: number;
  every_days: number;
  since: string;
  created_at: string;
  from: string;
  prints: number;
  print_s: number;
  used_g: number;
  days: number;
  /** Share of the interval used up: 1 = due, more = late (0 = no interval). */
  due: number;
  done: { id: number; job_id: number; done_at: string; note?: string; order_id?: number }[];
  order_id?: number;
}

export interface ServiceJobInput {
  name: string;
  note?: string;
  every_h: number;
  every_kg: number;
  every_days: number;
  since?: string;
}

export interface ServiceItem {
  id: number;
  order_id: number;
  kind: 'job' | 'part';
  ref_id: number;
  name: string;
  done_at?: string;
}

/** A service of one printer given to the operator for a day; the printer takes no print until it is finished. */
export interface ServiceOrder {
  id: number;
  printer_id: string;
  day: string;
  note?: string;
  created_at: string;
  finished_at?: string;
  items: ServiceItem[];
}

export interface ServicePlan {
  printer_id: string;
  day: string;
  note?: string;
  jobs: number[];
  parts: number[];
}

export function listServiceJobs(printerID = ''): Promise<ServiceJob[]> {
  return call('GET', printerID ? `/api/printers/${encodeURIComponent(printerID)}/service-jobs` : '/api/service/jobs');
}
export function addServiceJob(printerID: string, j: ServiceJobInput): Promise<ServiceJob> {
  return call('POST', `/api/printers/${encodeURIComponent(printerID)}/service-jobs`, j);
}
export function updateServiceJob(id: number, j: ServiceJobInput): Promise<{ ok: boolean }> {
  return call('PUT', `/api/service/jobs/${id}`, j);
}
export function deleteServiceJob(id: number): Promise<{ ok: boolean }> {
  return call('DELETE', `/api/service/jobs/${id}`);
}
export function serviceJobDone(id: number, at?: string, note?: string): Promise<unknown> {
  return call('POST', `/api/service/jobs/${id}/done`, { at: at ?? '', note: note ?? '' });
}
export function deleteServiceDone(id: number): Promise<{ ok: boolean }> {
  return call('DELETE', `/api/service/done/${id}`);
}
export function listServiceOrders(days = 30): Promise<{ orders: ServiceOrder[]; today: string }> {
  return call('GET', `/api/service/orders?days=${days}`);
}
export function planService(orders: ServicePlan[]): Promise<ServiceOrder[]> {
  return call('POST', '/api/service/orders', { orders });
}
export function moveServiceOrder(id: number, day: string, note: string): Promise<{ ok: boolean }> {
  return call('PUT', `/api/service/orders/${id}`, { day, note });
}
export function cancelServiceOrder(id: number): Promise<{ ok: boolean }> {
  return call('DELETE', `/api/service/orders/${id}`);
}
export function finishServiceOrder(id: number): Promise<{ ok: boolean }> {
  return call('POST', `/api/service/orders/${id}/finish`);
}
export function tickServiceItem(id: number, done: boolean): Promise<{ ok: boolean }> {
  return call(done ? 'POST' : 'DELETE', `/api/service/items/${id}/done`);
}

/** What is left of a service job's interval, e.g. "12 h / 0.8 kg / 20 days", or how late it is. */
export function serviceLeft(j: ServiceJob): string {
  const parts: string[] = [];
  if (j.every_h > 0) parts.push(`${Math.round(Math.abs(j.every_h - j.print_s / 3600))} h`);
  if (j.every_kg > 0) parts.push(`${fmtKg(Math.abs(j.every_kg * 1000 - j.used_g), 1)}`);
  if (j.every_days > 0) parts.push(say`${Math.round(Math.abs(j.every_days - j.days))} days`);
  if (!parts.length) return '';
  return j.due >= 1 ? j.due > 1.05 ? say('due - late') : say('due') : say`${parts.join(' / ')} left`;
}

/** The intervals of a job, e.g. "every 200 h or 30 days". */
export function serviceEvery(j: { every_h: number; every_kg: number; every_days: number }): string {
  const parts: string[] = [];
  if (j.every_h > 0) parts.push(`${j.every_h} h`);
  if (j.every_kg > 0) parts.push(fmtKg(j.every_kg * 1000));
  if (j.every_days > 0) parts.push(say`${j.every_days} days`);
  return parts.length ? say`every ${parts.join(say(' or '))}` : say('no interval');
}

/** A filament that wears nozzles faster: its grams count factor times toward the kilogram limit. */
export interface WearRule {
  match: string;
  factor: number;
}

export function wearRules(): Promise<WearRule[]> {
  return call('GET', '/api/nozzles/wear-rules');
}

export function setWearRules(rules: WearRule[]): Promise<WearRule[]> {
  return call('PUT', '/api/nozzles/wear-rules', rules);
}

/** The nozzles of a printer (installed first), with their work. */
export function listNozzles(printerID: string): Promise<Nozzle[]> {
  return call('GET', `/api/printers/${encodeURIComponent(printerID)}/nozzles`);
}

/** Records a nozzle put on an extruder; the one there before is taken off. */
export function installNozzle(printerID: string, n: NozzleInput): Promise<Nozzle> {
  return call('POST', `/api/printers/${encodeURIComponent(printerID)}/nozzles`, n);
}

export function updateNozzle(id: number, n: NozzleInput): Promise<{ ok: boolean }> {
  return call('PUT', `/api/nozzles/${id}`, n);
}

let plateTypes: Promise<PlateType[]> | null = null;

/** The known build plate types (fetched once). */
export function listPlateTypes(): Promise<PlateType[]> {
  plateTypes ??= call<PlateType[]>('GET', '/api/plates').catch((e) => {
    plateTypes = null;
    throw e;
  });
  return plateTypes;
}

/** Records the plate a person says is on a printer ('' = unknown). */
export function setPlate(id: string, plate: string): Promise<{ plate: PlateState | null }> {
  return call('PUT', `/api/printers/${encodeURIComponent(id)}/plate`, { plate });
}

/** Says which of the farm's plates is on a printer, with its side up (0 = not known); unit -1 = not known which. */
export function setPlateUnit(id: string, unit: number, side: number): Promise<{ plate: PlateState | null }> {
  return call('PUT', `/api/printers/${encodeURIComponent(id)}/plate`, { unit, side });
}

/** The farm's build plates with what each printed, and how long thrown away ones lasted. */
export function listPlateUnits(): Promise<{ units: PlateUnitView[]; life: PlateTypeLife[] }> {
  return call('GET', '/api/plate-units');
}

export function addPlateUnit(u: Partial<PlateUnit>): Promise<PlateUnit> {
  return call('POST', '/api/plate-units', u);
}

export function editPlateUnit(id: number, u: Partial<PlateUnit>): Promise<{ ok: boolean }> {
  return call('PUT', `/api/plate-units/${id}`, u);
}

/** Marks a plate thrown away, with why. */
export function retirePlateUnit(id: number, reason: string): Promise<{ ok: boolean }> {
  return call('POST', `/api/plate-units/${id}/retire`, { reason });
}

export function restorePlateUnit(id: number): Promise<{ ok: boolean }> {
  return call('POST', `/api/plate-units/${id}/restore`);
}

/** Removes a plate entered by mistake (only one nothing was printed on). */
export function deletePlateUnit(id: number): Promise<{ ok: boolean }> {
  return call('DELETE', `/api/plate-units/${id}`);
}

/** Asks the printer (or its camera) which plate is on it; the head moves. */
export function checkPlate(id: string): Promise<{ plate: PlateState }> {
  return call('POST', `/api/printers/${encodeURIComponent(id)}/plate/check`);
}

/** Records why a person stopped a print. */
export function setStopReason(jobID: number, reason: string): Promise<{ ok: boolean }> {
  return call('PUT', `/api/jobs/${jobID}/stop-reason`, { reason });
}

export function updatePrinter(id: string, patch: { label?: string; name?: string }): Promise<Status> {
  return call('PATCH', `/api/printers/${encodeURIComponent(id)}`, patch);
}

export function listFiles(id: string, dir: string): Promise<{ dir: string; files: FileEntry[] }> {
  return call('GET', `/api/printers/${encodeURIComponent(id)}/files?dir=${encodeURIComponent(dir)}`);
}

export function scanStorage(id: string): Promise<StorageUsage> {
  return call('POST', `/api/printers/${encodeURIComponent(id)}/storage/scan`);
}

export function deleteFiles(
  id: string,
  paths: string[],
): Promise<{ deleted: number; rejected: { path: string; reason: string }[] | null }> {
  return call('POST', `/api/printers/${encodeURIComponent(id)}/files/delete`, { paths });
}

export function setRecording(id: string, mode: 'off' | 'once' | 'always'): Promise<Status> {
  return call('PUT', `/api/printers/${encodeURIComponent(id)}/recording`, { mode });
}

export function archiveFiles(id: string, paths: string[]): Promise<{ ok: boolean; dest: string }> {
  return call('POST', `/api/printers/${encodeURIComponent(id)}/files/archive`, { paths });
}

export function printerJobs(id: string, limit = 20): Promise<Job[]> {
  return call('GET', `/api/jobs?printer=${encodeURIComponent(id)}&limit=${limit}`);
}

/** One page of a printer's jobs, newest first, and how many there are in all. */
export async function printerJobsPage(id: string, limit: number, offset: number): Promise<{ jobs: Job[]; total: number }> {
  const r = await fetch(`/api/jobs?printer=${encodeURIComponent(id)}&limit=${limit}&offset=${offset}`);
  const data = await r.json().catch(() => ({}));
  if (!r.ok) throw new Error(serverText(data.error) || `${r.status} ${r.statusText}`);
  return { jobs: data as Job[], total: Number(r.headers.get('X-Total-Count') ?? (data as Job[]).length) };
}

export function unlinkedMedia(id: string, limit = 500): Promise<Media[]> {
  return call('GET', `/api/media?printer=${encodeURIComponent(id)}&unlinked=1&limit=${limit}`);
}

export function mediaURL(m: Media, download = false): string {
  return `/media/${m.id}${download ? '?download=1' : ''}`;
}

export function hmsRules(): Promise<HMSRule[]> {
  return call('GET', '/api/hms/rules');
}

export function setHMSRule(code: string, level: Level, note = ''): Promise<HMSRule> {
  return call('PUT', `/api/hms/rules/${encodeURIComponent(code)}`, { level, note });
}

export function deleteHMSRule(code: string): Promise<unknown> {
  return call('DELETE', `/api/hms/rules/${encodeURIComponent(code)}`);
}

/** A page of a printer's events, newest first, without the ignored errors. */
export async function printerEventsPage(id: string, limit: number, offset: number): Promise<{ events: FarmEvent[]; total: number }> {
  const r = await fetch(`/api/events?printer=${encodeURIComponent(id)}&limit=${limit}&offset=${offset}`);
  const data = await r.json().catch(() => ({}));
  if (!r.ok) throw new Error(serverText(data.error) || `${r.status} ${r.statusText}`);
  return { events: data as FarmEvent[], total: Number(r.headers.get('X-Total-Count') ?? (data as FarmEvent[]).length) };
}

/** A block of a page that can be arranged. */
export interface LayoutBlock {
  id: string;
  width: number; // columns, 1 to 3
  closed?: boolean;
}

export function getLayout(page: string): Promise<LayoutBlock[]> {
  return call('GET', `/api/layouts/${page}`);
}

/** Saves how the blocks of a page are arranged; an empty list = the page's own layout. */
export function saveLayout(page: string, blocks: LayoutBlock[]): Promise<{ ok: boolean }> {
  return call('PUT', `/api/layouts/${page}`, blocks);
}

export interface AddPrinterRequest {
  brand: 'bambu' | 'klipper';
  host: string;
  access_code?: string;
  label?: string;
  name?: string;
}

export function addPrinter(req: AddPrinterRequest): Promise<Status> {
  return call('POST', '/api/printers', req);
}

export function removePrinter(id: string): Promise<{ ok: boolean }> {
  return call('DELETE', `/api/printers/${encodeURIComponent(id)}`);
}

export function scanNetwork(): Promise<Candidate[]> {
  return call('POST', '/api/discovery/scan');
}

export function tryAccessCode(code: string, host: string): Promise<{ attempts: CodeAttempt[] }> {
  return call('POST', '/api/discovery/code', { code, host });
}

export interface DataPart {
  name: string;
  path: string;
  bytes: number;
  files: number;
}

export interface MoveResult {
  from: string;
  to: string;
  ok: boolean;
  error?: string;
  bytes: number;
  files: number;
  left_behind?: string[];
}

export interface DataFolder {
  root: string;
  db: string;
  projects: string;
  media: string;
  backups: string;
  logs: string;
  raw: string;
  media_override?: string;
  config_path: string;
  free_bytes: number;
  parts: DataPart[];
  moving?: string;
  last_move?: MoveResult;
}

export interface FolderListing {
  path: string;
  parent: string;
  folders: string[];
}

export function dataFolder(): Promise<DataFolder> {
  return call('GET', '/api/server/storage');
}

export function checkDataFolder(path: string): Promise<{ ok: boolean; path: string; free_bytes: number }> {
  return call('POST', '/api/server/storage/check', { path });
}

export function moveDataFolder(path: string): Promise<{ ok: boolean; path: string }> {
  return call('POST', '/api/server/storage/move', { path });
}

export function browseFolders(path: string): Promise<FolderListing> {
  return call('GET', `/api/server/folders?path=${encodeURIComponent(path)}`);
}

export interface PrinterGroup {
  id: string;
  name: string;
  kind: 'all' | 'model' | 'custom';
  model?: string;
  printer_ids: string[];
}

export function listGroups(): Promise<PrinterGroup[]> {
  return call('GET', '/api/groups');
}

export function saveGroup(g: { id?: string; name: string; printer_ids: string[] }): Promise<PrinterGroup> {
  return g.id
    ? call('PUT', `/api/groups/${encodeURIComponent(g.id)}`, g)
    : call('POST', '/api/groups', g);
}

export function deleteGroup(id: string): Promise<{ ok: boolean }> {
  return call('DELETE', `/api/groups/${encodeURIComponent(id)}`);
}

// --- print projects ---

export type ProjectKind = 'permanent' | 'one_off';
export type FileKind = 'model' | 'slicer' | 'print' | 'image' | 'other';

export interface Project {
  id: number;
  code: string;
  name: string;
  folder: string;
  kind: ProjectKind;
  category_id: number; // 0 = no category
  archived: boolean;
  notes: string;
  tags: string[];
  allow: string[];
  deny: string[];
  cover_path: string; // the picture a person chose, '' = automatic
  parent_id: number; // the catalog product a one-off order was made for, 0 = none
  order_ref: string; // the shop's order number of a one-off order, '' = none
  created_at: string;
  updated_at: string;
}

export interface ProjectSummary extends Project {
  cover?: number;
  counts: Partial<Record<FileKind, number>>;
  models: string[];
  variants: number; // named variants with files
  delete_at?: string; // when the farm deletes a one-off product by itself
}

export interface Filament {
  slot?: number;
  type?: string;
  color?: string;
  profile?: string;
  used_g?: number;
  used_m?: number;
}

export interface Plate {
  index: number;
  name?: string;
  objects?: string[];
  time_s?: number;
  weight_g?: number;
  filaments?: Filament[];
}

export interface FileMeta {
  sliced: boolean;
  app?: string;
  printer_model?: string;
  printer_profile?: string;
  nozzle?: number;
  layer_height?: number;
  print_profile?: string;
  bed_type?: string;
  time_s?: number;
  weight_g?: number;
  filament_changes?: number; // how often the print switches filament (sliced)
  filaments?: Filament[];
  plates?: Plate[];
  error?: string;
}

export interface ProjectFile {
  id: number;
  project_id: number;
  path: string;
  name: string;
  kind: FileKind;
  size: number;
  mod_time: string;
  meta?: FileMeta;
  thumb: boolean;
  added_at: string;
  variant: string; // "" = default variant
  estimate?: FileMeta; // what the slicer says (time, weight, filaments per plate), once sliced
  slice?: SliceState;
  // The project switched to the other printer models of the farm.
  models?: ModelSlice[];
}

/** How a slicer project is switched to another printer model (presets used, or why it cannot be). */
export interface Switch {
  model: string;
  from: string;
  machine?: string;
  process?: string;
  process_from?: string; // the project's own process when the printer has no preset of that name
  filaments?: string[];
  problem?: 'no_presets' | 'nozzles' | 'no_process' | 'no_filament' | 'does_not_fit' | 'locked';
  text?: string;
}

export interface SliceState {
  // cannot: the project cannot be switched to that printer model (switch.text says why)
  state: 'queued' | 'slicing' | 'done' | 'failed' | 'no_slicer' | 'cannot';
  slicer?: string;
  error?: string;
  log?: string;
  at?: string;
  switch?: Switch;
  colours?: ColourCheck;
  findings?: Finding[]; // what is wrong with the project (its own printer model only)
  fixing?: boolean; // the farm is repairing it now
  fix_error?: string; // why the repair did not work
}

/** Something wrong with a slicer project; fix: the farm can repair it (fix_text says how). */
export interface Finding {
  code: 'slicer' | 'mesh' | 'tower' | 'wall_angle';
  level: 'error' | 'warning';
  text: string;
  fix?: string;
  fix_text?: string;
}

/** Check of the filaments per layer of a multi-colour project sliced by Bambu Studio, against OrcaSlicer.
 * ok: alike; fixed: Bambu Studio was wrong, the OrcaSlicer print file is used; differs: wrong and not replaced;
 * unchecked: could not be compared. */
export interface ColourCheck {
  state: 'ok' | 'fixed' | 'differs' | 'unchecked';
  text?: string;
}

export interface ModelSlice {
  model: string;
  slice: SliceState;
  estimate?: FileMeta;
}

export interface Target {
  printer_id: string;
  model: string;
  ready: boolean;
  file_ids?: number[];
}

export interface ProjectDetail {
  project: Project;
  dir: string;
  files: ProjectFile[];
  targets: Target[];
  variants: Variant[];
  delete_at?: string; // when the farm deletes a one-off product by itself
}

export interface PlateInfo {
  index: number;
  name?: string; // the plate's name in the slicer project
  pieces: number; // objects on the plate, 0 = unknown
  time_s?: number;
  weight_g?: number;
  changes?: number; // filament changes
}

export interface VariantModel {
  model: string;
  files: number;
  plates: PlateInfo[];
  time_s: number;
  weight_g: number;
  changes: number; // filament changes, all plates
  from?: string; // prints the project of this model, switched to it
  switch?: Switch;
  state?: SliceState['state'];
  error?: string;
  colours?: ColourCheck;
}

export interface Variant {
  name: string; // "" = default (files right in slicer/)
  files: number; // slicer projects
  photos: number; // own photos (in the variant's folder)
  models: VariantModel[];
  cover?: number; // file shown as its picture: newest own photo, then a sent render, then its slicer preview
  // What a sending program made the variant with (generator_params.json in its folder).
  params?: { source?: string; sent_at?: string; params?: Record<string, unknown> };
  lock_model: boolean; // printed only on the printer model of its project
}

export interface Category {
  id: number;
  name: string;
  position: number;
  projects: number;
}

export function listCategories(): Promise<Category[]> {
  return call('GET', '/api/categories');
}

export function createCategory(name: string): Promise<Category> {
  return call('POST', '/api/categories', { name });
}

export function renameCategory(id: number, name: string): Promise<Category[]> {
  return call('PUT', `/api/categories/${id}`, { name });
}

export function deleteCategory(id: number): Promise<Category[]> {
  return call('DELETE', `/api/categories/${id}`);
}

export function orderCategories(ids: number[]): Promise<Category[]> {
  return call('PUT', '/api/categories/order', { ids });
}

export function createVariant(id: number, name: string): Promise<ProjectDetail> {
  return call('POST', `/api/projects/${id}/variants`, { name });
}

export function renameVariant(id: number, from: string, name: string): Promise<ProjectDetail> {
  return call('PUT', `/api/projects/${id}/variants/${encodeURIComponent(from)}`, { name });
}

export function setVariantSettings(id: number, variant: string, lockModel: boolean): Promise<ProjectDetail> {
  return call('PUT', `/api/projects/${id}/variant-settings?variant=${encodeURIComponent(variant)}`, {
    lock_model: lockModel,
  });
}

export function deleteVariant(id: number, name: string): Promise<ProjectDetail> {
  return call('DELETE', `/api/projects/${id}/variants/${encodeURIComponent(name)}`);
}

export interface ProjectInput {
  name?: string;
  kind?: ProjectKind;
  category_id?: number;
  archived?: boolean;
  notes?: string;
  tags?: string[];
  allow?: string[];
  deny?: string[];
  cover_path?: string;
  order_ref?: string;
}

export interface UploadResult {
  name: string;
  file?: ProjectFile;
  error?: string;
  exists?: boolean;
}

export function listProjects(): Promise<ProjectSummary[]> {
  return call('GET', '/api/projects');
}

export function projectTags(): Promise<{ tag: string; count: number }[]> {
  return call('GET', '/api/projects/tags');
}

export function createProject(input: ProjectInput): Promise<Project> {
  return call('POST', '/api/projects', input);
}

export function getProject(id: number): Promise<ProjectDetail> {
  return call('GET', `/api/projects/${id}`);
}

// What was printed of a product and of the one-off orders made for it.
export interface PrintCount {
  prints: number;
  good: number;
  failed: number;
  grams: number;
  hours: number;
  sets: number; // whole sets: every plate of the variant printed well
}

export interface PrintedVariant extends PrintCount {
  name: string;
  plates: number;
  last?: string;
}

export interface PrintedOrder extends PrintCount {
  id: number;
  code: string;
  name: string;
  order_ref?: string;
  deleted: boolean;
  created_at: string;
  deleted_at?: string;
  variants: PrintedVariant[];
  last?: string;
}

export interface ProductTotals {
  project_id: number;
  own: PrintCount;
  variants: PrintedVariant[];
  orders: PrintedOrder[];
  orders_total: PrintCount;
  all: PrintCount;
}

export function getProductTotals(id: number): Promise<ProductTotals> {
  return call('GET', `/api/projects/${id}/summary`);
}

export function setProjectParent(id: number, parentID: number): Promise<Project> {
  return call('PUT', `/api/projects/${id}/parent`, { parent_id: parentID });
}

export function updateProject(id: number, input: ProjectInput): Promise<ProjectDetail> {
  return call('PATCH', `/api/projects/${id}`, input);
}

export function deleteProject(id: number): Promise<{ ok: boolean }> {
  return call('DELETE', `/api/projects/${id}`);
}

export function deleteProjectFile(id: number, fileID: number): Promise<{ ok: boolean }> {
  return call('DELETE', `/api/projects/${id}/files/${fileID}`);
}

export function openOnServer(id: number, fileID = 0): Promise<{ ok: boolean }> {
  return call('POST', `/api/projects/${id}/open`, { file_id: fileID });
}

export function projectFileURL(id: number, fileID: number, download = false): string {
  return `/api/projects/${id}/files/${fileID}${download ? '?download=1' : ''}`;
}

// size: 's' small copy for lists, 'm' for cards, '' the full picture. The
// version (a change time) lets the browser keep the picture.
export function projectThumbURL(id: number, fileID: number, version = '', size: '' | 's' | 'm' = ''): string {
  const q = new URLSearchParams();
  if (size) q.set('size', size);
  if (version) q.set('v', version);
  const qs = q.toString();
  return `/api/projects/${id}/files/${fileID}/thumb${qs ? '?' + qs : ''}`;
}

/** Uploads files to a project; onProgress gets 0..1. */
export function uploadProjectFiles(
  id: number,
  files: File[],
  replace: boolean,
  onProgress?: (part: number) => void,
  variant = '',
): Promise<UploadResult[]> {
  return new Promise((resolve, reject) => {
    const form = new FormData();
    for (const f of files) form.append('files', f, f.name);
    const xhr = new XMLHttpRequest();
    const q = new URLSearchParams();
    if (replace) q.set('replace', '1');
    if (variant) q.set('variant', variant);
    const qs = q.toString();
    xhr.open('POST', `/api/projects/${id}/files${qs ? '?' + qs : ''}`);
    xhr.upload.onprogress = (e) => {
      if (e.lengthComputable && onProgress) onProgress(e.loaded / e.total);
    };
    xhr.onload = () => {
      let data: { results?: UploadResult[]; error?: string } = {};
      try {
        data = JSON.parse(xhr.responseText);
      } catch {
        // not JSON
      }
      if (xhr.status >= 200 && xhr.status < 300) resolve(data.results ?? []);
      else reject(new Error(serverText(data.error) || `${xhr.status} ${xhr.statusText}`));
    };
    xhr.onerror = () => reject(new Error(say('upload failed: connection lost')));
    xhr.send(form);
  });
}

// --- sending a project file to a printer ---

export interface Issue {
  code: string;
  text: string;
}

export interface FilamentMatch {
  slot: number;
  type: string;
  color: string;
  used_g?: number;
  match: 'exact' | 'close' | 'any' | 'manual' | 'none';
  tray?: SlotRef; // the slot that would feed it
  tray_name?: string;
  tray_type?: string;
  tray_color?: string;
  tray_left_g?: number;
}

export interface CheckResult {
  ok: boolean;
  printer_id: string;
  plate: number;
  plates?: number[];
  file_model: string;
  model_from?: 'file' | 'name';
  nozzle?: number;
  time_s?: number;
  weight_g?: number;
  problems: Issue[];
  warnings: Issue[];
  filaments: FilamentMatch[];
  switch?: Switch; // the project is made for another model and switched to this printer
}

export interface PrintResponse {
  ok: boolean;
  confirmed?: boolean;
  message?: string;
  error?: string;
  result?: CheckResult;
}

/** Repairs a slicer project in the background and saves it in the project (slice.fixing, slice.fix_error). */
export function fixProjectFile(id: number, fileID: number): Promise<{ ok: boolean }> {
  return call('POST', `/api/projects/${id}/files/${fileID}/fix`, {});
}

export function resliceFile(id: number, fileID: number): Promise<{ ok: boolean }> {
  return call('POST', `/api/projects/${id}/files/${fileID}/slice`);
}

export interface BackupSettings {
  enabled: boolean;
  time: string; // HH:MM, server local time
  keep: number;
}

export interface BackupCopy {
  name: string;
  size: number;
  created: string;
}

export interface BackupStatus extends BackupSettings {
  dir: string;
  next_at?: string;
  last?: { at: string; ok: boolean; name?: string; error?: string };
  copies: BackupCopy[];
}

export function backups(): Promise<BackupStatus> {
  return call('GET', '/api/server/backups');
}

export function saveBackupSettings(s: BackupSettings): Promise<BackupStatus> {
  return call('PUT', '/api/server/backups/settings', s);
}

export function backupNow(): Promise<BackupCopy> {
  return call('POST', '/api/server/backups');
}

// ---- Farm power: soft restart / shutdown ----

export type PowerAction = 'restart_server' | 'restart_pc' | 'shutdown_pc' | 'stop_server';

export interface PowerActivity {
  id: number;
  what: string;
  since: string;
}

export interface PowerStatus {
  stopping: boolean;
  action?: PowerAction;
  phase?: 'waiting' | 'backup' | 'stopping';
  since?: string;
  force?: boolean;
  busy: PowerActivity[];
  backup_error?: string;
  supported: PowerAction[];
}

export function powerStatus(): Promise<PowerStatus> {
  return call('GET', '/api/server/power');
}

export function powerRequest(action: PowerAction, force = false): Promise<PowerStatus> {
  return call('POST', '/api/server/power', { action, force });
}

export function powerCancel(): Promise<PowerStatus> {
  return call('POST', '/api/server/power/cancel');
}

// ---- Print queue ----

// file: the colours of the 3MF; manual: any colour, slots chosen at start;
// same: as manual, but the colours of the first start are fixed for every plate.
export type ColorRule = 'file' | 'manual' | 'same' | 'one';

// TaskColor is the material and colour fixed for a filament under the rules "same" and "one".
export interface TaskColor {
  type: string;
  color: string; // #RRGGBB
}

export interface TaskPlate {
  plate: number;
  copies: number;
  done: number;
  manual_done?: number; // part of done set by hand, not counted from prints
  printing: number;
  left: number; // still to be started
  of?: number; // prints only some things (parts) of this plate again
  parts?: { key: string; label: string }[];
  pieces: number;
  name?: string; // the plate's name in the slicer project
  time_s?: number;
  weight_g?: number;
  grams?: { slot: number; used_g: number }[]; // per filament of the file, one copy (0 until sliced)
  models: string[];
  // Serial task: copies, done, printing and left count pieces.
  per_plate?: Record<string, number>; // set by a person, by the model of the slicer project
  per?: number; // pieces one print gives on the first of models
  per_model?: Record<string, number>; // on each of models
  extra?: number; // pieces more than asked, with the prints running and planned
}

/** One kind of product of a task that prints several on one plate. */
export interface TaskKind {
  name: string;
  project_id: number;
  variant: string;
  pieces: number;
  done: number;
  spare?: number;
  printing: number;
  left: number;
}

export interface QueueTask {
  kinds?: TaskKind[]; // several kinds on one plate; the project is then the farm's own mix of them
  id: number;
  project_id: number;
  project_code: string;
  project_name: string;
  project_order?: string; // the shop order number of a one-off order
  file?: number; // the slicer project something is wrong with (slice)
  slice?: SliceState;
  variant: string;
  name: string;
  sets: number;
  pieces?: number; // serial task: this many good pieces are asked for
  series_id?: number; // the series the task is a row of
  series?: string; // and its name
  only_printers?: string[]; // printer ids the task may go to (none = any the product may go to)
  auto_copies?: number; // the farm lays out at most this many copies of the project on a plate
  spare?: number; // percent expected to come out bad: that many more are printed at once
  due_at?: string; // when it should be ready
  quiet?: boolean; // no printing in the quiet hours
  due?: { ready: number; of: number; first?: number }; // ready by due_at by the plan; first: if it were first in the queue
  colors: ColorRule;
  night: boolean; // long plates in the night window
  color_set?: Record<string, TaskColor>; // fixed colours by filament number (rules "same", "one")
  status: 'active' | 'paused' | 'done';
  position: number;
  notes: string;
  created_at: string;
  done_at?: string;
  plates: TaskPlate[];
  models: string[];
  cover?: number; // project file whose picture shows the task
  cover_time?: string;
  filaments: Filament[]; // of the slicer project
  printers: TaskPrinter[];
  problem?: string;
  prints: TaskPrint[]; // prints of the task now: sending, printing, on the bed
  issues: TaskIssue[]; // failed or stopped prints not marked as seen
  plan?: TaskPlan;
  started: boolean; // a plate was started: the colour rule is fixed
}

/** A print of a task on one printer now. */
export interface TaskPrint {
  printer_id: string;
  label: string;
  plate: number;
  state: 'sending' | 'printing' | 'paused' | 'on_bed';
  result?: 'finished' | 'failed' | 'canceled'; // of a print on the bed
  error?: string; // what is wrong with the printer while it prints the task
}

/** A failed or stopped print of a task. */
export interface TaskIssue {
  job_id: number;
  printer_id: string;
  label: string;
  plate: number;
  plate_name?: string;
  result: 'failed' | 'canceled' | 'rejected'; // rejected: finished, found bad by a person
  started_at: string;
  ended_at: string;
  reason?: string;
}

export interface PlateCheck {
  plate: number;
  check: CheckResult;
  end_at?: string; // when the plate would end if started now
  pieces?: number; // pieces the print gives (serial task)
  counts?: number[]; // of each kind (task with kinds)
  copies?: number; // laid out by the farm; given back at the start
  max_copies?: number; // a full plate, more than the task may need
  copy_times?: number[]; // the slicer's seconds for 1, 2, ... copies
  planned_copies?: number; // the page only: a person chose another number than this
}

/** A printer a task may go to; a free one comes with the check of every plate still to start. */
export interface TaskPrinter {
  printer_id: string;
  label: string;
  name: string;
  model: string;
  state: string;
  free: boolean;
  reason?: string;
  ready: boolean;
  plates: PlateCheck[];
  switched?: boolean; // the variant's project is made for another model (from), switched to this one
  from?: string;
  cannot_print?: boolean; // the project cannot be switched to this model (reason)
  next?: number; // the plate the task's plan gives this printer next
}

/** The proposed split of a task's plates left over its printers (earliest end of the task). */
export interface TaskPlan {
  done_at: string;
  in_order_at?: string; // the end with plates started in number order
  exact: boolean;
  printers: {
    printer_id: string;
    label: string;
    free_at: string;
    factor: number;
    plates: { plate: number; start_at: string; end_at: string; pieces?: number }[];
  }[];
  unknown?: number[]; // plates with no time yet (not sliced)
  note?: string; // what the plan could not keep to
}

export interface QueueOverview {
  tasks: QueueTask[];
  night: NightWindow;
  hours: FarmHours;
}

/** When a person is at the printers (Monday first; null = always), and the hours without printing for series marked quiet. */
export interface FarmHours {
  work: { days: NightWindow[][] } | null;
  quiet: NightWindow;
}

export function getFarmHours(): Promise<FarmHours> {
  return call('GET', '/api/queue/hours');
}

export function setFarmHours(h: FarmHours): Promise<FarmHours> {
  return call('PUT', '/api/queue/hours', h);
}

// When nobody is at the printers ("HH:MM" local time): tasks marked "night"
// start their long plates in it.
export interface NightWindow {
  from: string;
  to: string;
}

export function getNight(): Promise<NightWindow> {
  return call('GET', '/api/queue/night');
}

export function setNight(w: NightWindow): Promise<NightWindow> {
  return call('PUT', '/api/queue/night', w);
}

export interface TaskInput {
  project_id?: number;
  variant?: string;
  sets?: number;
  per_plate?: PerPlate; // serial task
  colors: ColorRule;
  name: string;
  notes: string;
  status?: 'active' | 'paused';
  reset_colors?: boolean; // forget the colours fixed under "same" / "one"
  night?: boolean; // long plates in the night window, short ones in the day
}

/** One row of a new series: a variant of a product and the good products wanted. */
export interface SeriesRow {
  project_id: number;
  variant: string;
  pieces: number;
  per_plate: PerPlate;
  colors: ColorRule;
  auto_copies?: number;
  spare?: number;
}

/** What the farm can lay out for a row and how long each choice takes. */
export interface SeriesForecast {
  state: 'working' | 'done' | 'cannot'; // working: ask again
  error?: string;
  models: { model: string; state: string; max?: number; error?: string }[];
  options: ForecastOption[]; // fewest copies first
  printers: string[]; // labels counted
  offline: string[]; // labels left out, not connected
  busy: { label: string; until: string }[]; // printers with other work planned before it
}
export interface ForecastOption {
  copies: number; // at most, on one plate
  done_at: string;
  time_s: number;
  first_at?: string; // when, if the series were the first in the queue (only when earlier)
  prints: number;
  pieces: number;
  longest_s: number;
  by_due?: number; // ready by the due time
  printers: { label: string; prints: number[] }[]; // products of each print
}

export interface ForecastRow {
  project_id: number;
  variant: string;
  pieces: number;
  per_plate: PerPlate;
  spare: number;
  copies?: number; // chosen for a row before
}
export function seriesForecast(
  input: ForecastRow & { only_printers: string[]; due_at?: string; quiet?: boolean; before?: ForecastRow[] },
): Promise<SeriesForecast> {
  return call('POST', '/api/series/forecast', input);
}

/** How many products of a variant came out bad in its last series; spare: the percent that covers it (left out: too few to tell). */
export interface Scrap {
  prints: number;
  pieces: number;
  bad: number;
  spare?: number;
}
export function seriesScrap(project: number, variant: string): Promise<Scrap> {
  return call('GET', `/api/series/scrap?project=${project}&variant=${encodeURIComponent(variant)}`);
}

/** A production run: serial tasks made together; the queue prints its rows. */
export interface Series {
  id: number;
  name: string;
  notes: string;
  created_at: string;
  status: 'active' | 'paused' | 'done' | 'empty';
  rows: QueueTask[]; // without printers and plan
}

export function listSeries(): Promise<Series[]> {
  return call('GET', '/api/series');
}

export function createSeries(input: { name: string; notes: string; only_printers: string[]; rows: SeriesRow[]; mix?: boolean; due_at?: string; quiet?: boolean }): Promise<{ id: number }> {
  return call('POST', '/api/series', input);
}

export function updateSeries(id: number, input: { name: string; notes: string; status?: 'active' | 'paused'; due_at?: string; quiet?: boolean }): Promise<{ ok: boolean }> {
  return call('PUT', `/api/series/${id}`, input);
}

export function deleteSeries(id: number): Promise<{ ok: boolean }> {
  return call('DELETE', `/api/series/${id}`);
}

export function getQueue(): Promise<QueueOverview> {
  return call('GET', '/api/queue');
}

export function createTask(input: TaskInput): Promise<{ id: number }> {
  return call('POST', '/api/queue/tasks', input);
}

export function updateTask(id: number, input: TaskInput): Promise<{ ok: boolean }> {
  return call('PUT', `/api/queue/tasks/${id}`, input);
}

export function deleteTask(id: number): Promise<{ ok: boolean }> {
  return call('DELETE', `/api/queue/tasks/${id}`);
}

/** Changes how many good products of a kind (from 1) a task with several kinds makes. */
export function setTaskKind(id: number, kind: number, pieces: number): Promise<{ ok: boolean }> {
  return call('PUT', `/api/queue/tasks/${id}/kinds/${kind}`, { pieces });
}

export function setTaskPlate(id: number, plate: number, copies: number, done: number, reason = ''): Promise<{ ok: boolean }> {
  return call('PUT', `/api/queue/tasks/${id}/plates/${plate}`, { copies, done, reason });
}

/** A finished print of a task plate, to find which one a bad copy came from. */
export interface PlatePrint {
  job_id: number;
  printer_id: string;
  label: string;
  printer_name: string;
  model: string;
  name: string;
  started_at: string;
  ended_at: string;
  rejected_at?: string;
  reject_reason?: string;
  reprint?: boolean;
  photo_id?: number;
  sliced_id?: number;
  bad_parts?: BadParts[]; // things of it found bad; the rest is good
  pieces?: number; // serial print: pieces on the plate
  good?: number; // and how many of them are good
  kinds?: { name?: string; pieces: number; good: number }[]; // several kinds on the plate
}

export function platePrints(task: number, plate: number): Promise<PlatePrint[]> {
  return call('GET', `/api/queue/tasks/${task}/plates/${plate}/prints`);
}

/** Marks a finished print found bad afterwards; reprint takes it back from its task plate. */
export function markJobBad(job: number, reason: string, reprint: boolean, parts?: string[]): Promise<{ ok: boolean }> {
  return call('POST', `/api/jobs/${job}/bad`, { reason, reprint, parts });
}

/** What was on the plate of a print, to say which of it is bad. */
export interface JobParts {
  can: boolean;
  why?: string; // why they cannot be marked one by one
  reprint: boolean; // the task is still there to print them again
  replaced?: boolean; // the slicer project was replaced since: its plate of this number is another one
  plate: number;
  plate_name?: string;
  bad?: BadParts[]; // marked before
  bed_w: number;
  bed_h: number;
  parts: { key: string; label: string; name?: string; share: number; rows?: number[] }[]; // rows: runs of 1 mm cells (row, first, last column)
}
export function jobParts(job: number): Promise<JobParts> {
  return call('GET', `/api/jobs/${job}/parts`);
}

/** Takes back a bad mark of some things of a print. */
export function unmarkBadParts(id: number): Promise<{ ok: boolean }> {
  return call('DELETE', `/api/bad-parts/${id}`);
}

/** The names of the things on every plate of a task. */
export function taskLabels(task: number): Promise<Record<string, string[]>> {
  return call('GET', `/api/queue/tasks/${task}/labels`);
}

/** One spool the operator is called to put into a slot. */
export interface LoadItem {
  unit: number;
  slot: number;
  slot_name: string;
  material: string;
  color: string; // RRGGBB
  color_name: string;
  profile_id?: string;
  out?: string; // what is in the slot now and comes out
  grams?: number;
}

/** A call to the operator to put spools in for the next print of a free printer. */
export interface LoadCall {
  id: string;
  printer_id: string;
  task_id?: number;
  task_name?: string;
  plate?: number;
  items: LoadItem[];
  at: string;
}

export function callOperator(c: Omit<LoadCall, 'id' | 'at'>): Promise<LoadCall> {
  return call('POST', '/api/operator/loads', c);
}

/** Closes a load call: the spools are in, or it is cancelled. */
export function closeLoad(id: string): Promise<{ ok: boolean }> {
  return call('DELETE', `/api/operator/loads/${encodeURIComponent(id)}`);
}

/** Takes back a "found bad" mark made by mistake. */
export function unmarkJobBad(job: number): Promise<{ ok: boolean }> {
  return call('DELETE', `/api/jobs/${job}/bad`);
}

/** Marks the failed prints of a task so far as seen (the task is no longer shown red). */
export function taskIssuesSeen(id: number): Promise<{ ok: boolean }> {
  return call('POST', `/api/queue/tasks/${id}/issues-seen`);
}

export function orderTasks(ids: number[]): Promise<{ ok: boolean }> {
  return call('PUT', '/api/queue/order', { ids });
}

/** Slices the plate, sends it and starts it; refusals come back with the check result. */
export interface SlotRef {
  unit: number;
  slot: number;
  ext_id?: number;
}

/** A print sliced and drawn, waiting for a person to confirm it. */
export interface PrepareResponse {
  ok: boolean;
  id?: string;
  result?: CheckResult;
  expires?: string;
  picture?: boolean;
  error?: string;
}

/** Slices a plate of a task for a printer and draws it: nothing is sent until startPrepared. */
export async function prepareQueued(
  printerID: string,
  taskID: number,
  plate: number,
  timelapse = false,
  slots: Record<number, SlotRef> = {},
  copies = 0,
  more = false, // copies may be over what is missing
): Promise<PrepareResponse> {
  const r = await fetch('/api/queue/prepare', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ printer_id: printerID, task_id: taskID, plate, copies, more, timelapse, slots }),
  });
  const data = (await r.json().catch(() => ({}))) as PrepareResponse;
  if (!r.ok && !data.error) data.error = `${r.status} ${r.statusText}`;
  data.error &&= serverText(data.error);
  if (!r.ok) data.ok = false;
  return data;
}

export function preparedPictureURL(id: string): string {
  return `/api/queue/prepared/${encodeURIComponent(id)}/picture`;
}

/** Sends a prepared print to its printer and starts it. */
export async function startPrepared(id: string): Promise<PrintResponse> {
  const r = await fetch(`/api/queue/prepared/${encodeURIComponent(id)}/start`, { method: 'POST' });
  const data = (await r.json().catch(() => ({}))) as PrintResponse;
  if (!r.ok && !data.error) data.error = `${r.status} ${r.statusText}`;
  data.error &&= serverText(data.error);
  return data;
}

/** Drops a prepared print: nothing is sent. */
export function cancelPrepared(id: string): Promise<{ ok: boolean }> {
  return call('POST', `/api/queue/prepared/${encodeURIComponent(id)}/cancel`);
}

export async function startQueued(
  printerID: string,
  taskID: number,
  plate: number,
  timelapse = false,
  slots: Record<number, SlotRef> = {},
): Promise<PrintResponse> {
  const r = await fetch('/api/queue/start', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ printer_id: printerID, task_id: taskID, plate, timelapse, slots }),
  });
  const data = (await r.json().catch(() => ({}))) as PrintResponse;
  if (!r.ok && !data.error) data.error = `${r.status} ${r.statusText}`;
  data.error &&= serverText(data.error);
  return data;
}

/** How live camera views decoded by the server are made (H2 series RTSP, Creality WebRTC). */
export interface CameraLive {
  width: number; // max width in pixels, 0 = as the camera sends it
  fps: number;
}

export interface CameraSettings {
  live: CameraLive;
  widths: number[];
  ffmpeg: boolean;
}

export interface CatalogInfo {
  version: number;
  codes: number;
  source: 'imported' | ''; // '' = no catalog yet: codes are shown with a link to Bambu's wiki
  download_url: string;
  creality: { date: string; codes: number; download_url: string }; // date '' = none yet
}

export function hmsCatalog(): Promise<CatalogInfo> {
  return call('GET', '/api/hms/catalog');
}

/** Has the server download the error texts of a maker; updated: false = those in use are the newest. */
export function downloadHmsCatalog(of: 'bambu' | 'creality'): Promise<{ updated: boolean; catalog: CatalogInfo }> {
  return call('POST', `/api/hms/catalog/download?of=${of}`);
}

/** Imports an error code catalog file (Bambu's JSON as saved from download_url, or the script with Creality's table). */
export async function importHmsCatalog(file: File): Promise<CatalogInfo> {
  const r = await fetch('/api/hms/catalog', { method: 'POST', body: file });
  const data = await r.json().catch(() => ({}));
  if (!r.ok) throw new Error(serverText(data.error) || r.statusText);
  return data as CatalogInfo;
}

export function cameraSettings(): Promise<CameraSettings> {
  return call('GET', '/api/camera/settings');
}

export function saveCameraSettings(live: CameraLive): Promise<{ ok: boolean }> {
  return call('PUT', '/api/camera/settings', live);
}

// --- the server itself ---

export function getHealth(): Promise<{ ok: boolean; version: string }> {
  return call('GET', '/api/server/health');
}

// --- picture printers show for a print ---

export type ScreenPictureSource = 'farm' | 'slicer';

export function getScreenPicture(): Promise<{ source: ScreenPictureSource }> {
  return call('GET', '/api/print/screen-picture');
}

export function setScreenPicture(source: ScreenPictureSource): Promise<{ ok: boolean }> {
  return call('PUT', '/api/print/screen-picture', { source });
}

// --- intake: projects sent by other programs ---

export interface IntakeSettings {
  keep_days: number; // one-off products are deleted this many days after they were printed
  api_version: number;
}

export function intakeSettings(): Promise<IntakeSettings> {
  return call('GET', '/api/intake/settings');
}

export function setIntakeSettings(keepDays: number): Promise<IntakeSettings> {
  return call('PUT', '/api/intake/settings', { keep_days: keepDays });
}

// --- slicer presets (sent by the Orca plugin) and slicer per printer model ---

export interface PresetInfo {
  source?: string;
  slicer?: string;
  slicer_version?: string;
  updated_at?: string;
  machines: number;
  processes: number;
  filaments: number;
}

export interface PresetModel {
  model: string;
  nozzles: number[];
  machines: string[];
  processes: number;
  filaments: number;
  ready: boolean;
}

export function getPresets(): Promise<{ info: PresetInfo; models: PresetModel[] }> {
  return call('GET', '/api/presets');
}

export function clearPresets(): Promise<{ info: PresetInfo }> {
  return call('DELETE', '/api/presets');
}

export type SlicerKind = '' | 'bambu' | 'orca';

export interface SlicerModel {
  model: string;
  slicer: SlicerKind; // '' = the slicer that made the project
}

export interface SlicersInfo {
  installed: { bambu_studio: string; orca_slicer: string };
  models: SlicerModel[];
}

export function getSlicers(): Promise<SlicersInfo> {
  return call('GET', '/api/slicers');
}

export function setSlicers(models: SlicerModel[]): Promise<SlicersInfo> {
  return call('PUT', '/api/slicers', { models });
}

// ---- Manager: purchases, filament stock, reports ----

export type ItemKind = 'filament' | 'nozzle' | 'plate' | 'part' | 'other';

export interface PurchaseItem {
  id?: number;
  kind: ItemKind;
  brand: string;
  product: string; // e.g. "PLA Matte", "Textured PEI plate"
  material: string; // filament only: PLA, PETG, ...
  color: string; // filament only: #RRGGBB
  color_name: string;
  qty: number;
  unit_g: number; // filament per spool, grams
  size: string; // nozzle diameter, plate size or type
  printer_model: string; // what it is for, "" = any
  price: number; // the line, 0 = not given
  note: string;
  used?: number; // plates or nozzles recorded from the line (read only)
}

export interface Purchase {
  id: number;
  bought_on: string; // YYYY-MM-DD
  shop: string;
  url: string;
  bundle: boolean;
  price: number; // the whole order, 0 = not given
  currency: string;
  note: string;
  created_at?: string;
  items: PurchaseItem[];
}

export interface FilamentCount {
  id: number;
  at: string;
  material: string;
  color: string;
  color_name: string;
  grams: number;
  note: string;
}

/** Filament a person took off the stock; empty = used up, the count was off. */
export interface FilamentWriteOff {
  id: number;
  at: string;
  material: string;
  color: string;
  color_name: string;
  grams: number;
  reason: 'empty' | 'thrown';
  note: string;
}

export interface StockLine {
  material: string;
  color: string;
  color_name: string;
  brands: string[];
  since: string;
  last_count?: string;
  bought_g: number;
  spools: number;
  used_g: number;
  left_g: number;
  prints: number;
  /** Spools of it the printers used up since then. */
  ran_out: number;
  /** What can be left at most if all of them were bought here; -1 = not known. */
  max_g: number;
  off_g: number; // written off
  done: boolean; // all written off, none bought since
}

/** A spool with a chip, counted by the farm wherever it goes. */
export interface SpoolInfo {
  uuid: string;
  type: string;
  name: string;
  color: string; // RRGGBB
  profile_id?: string;
  weight_g: number;
  start_g: number;
  start_src: '' | 'full' | 'printer' | 'person' | 'guess';
  started_at?: string;
  printer_id?: string;
  unit: number;
  slot: number;
  ext_id?: number;
  seen_at?: string;
  printer_g: number;
  printer_at?: string;
  emptied_at?: string;
  note?: string;
  left_g: number | null;
  used_g: number;
  prints: number;
  here: boolean;
  picked: boolean;
  runout?: SpoolEnd;
}

/** The end of a spool: used up by the printer, or written off by a person. */
export interface SpoolEnd {
  id: number;
  at: string;
  spool?: string;
  type: string;
  color: string;
  /** Counted by the farm, of start_g (-1 = not known). */
  counted_g: number;
  start_g: number;
  start_src?: string;
  by_person?: boolean;
  /** What was left on a spool written off; -1 = not said. */
  over_g: number;
}

export interface SpoolList {
  spools: SpoolInfo[];
  factor: { k: number; spools: number; need: number };
  runouts: SpoolEnd[];
}

export interface SpoolUse {
  job_id: number;
  filament: number;
  seq: number;
  printer_id: string;
  unit: number;
  slot: number;
  ext_id?: number;
  name: string;
  result: string;
  started_at: string;
  from_pct: number;
  grams: number;
  open?: boolean;
}

export function getSpools(): Promise<SpoolList> {
  return call('GET', '/api/spools');
}

export function getSpoolUses(uuid: string): Promise<SpoolUse[]> {
  return call('GET', `/api/spools/${encodeURIComponent(uuid)}/uses`);
}

export interface SpoolChange {
  left_g?: number;
  note?: string;
  empty?: boolean;
  /** What is left on a spool written off (with empty). */
  over_g?: number;
  /** It was new when first seen, whatever the AMS measured. */
  new?: boolean;
}

export function editSpool(uuid: string, c: SpoolChange): Promise<{ ok: boolean }> {
  return call('PATCH', `/api/spools/${encodeURIComponent(uuid)}`, c);
}

/** What a spool of the leftovers mode really is. */
export interface LeftFilament {
  type: string;
  color: string; // RRGGBB, '-' = a leftover nobody cares about
  name: string;
  spool?: string;
}

export interface LeftoversSlot {
  unit: number;
  slot: number;
  slot_name: string;
  state: 'feeding' | 'waiting' | 'empty';
  filament?: LeftFilament;
  /** A person has to say what was put in. */
  ask?: boolean;
  ready: boolean;
  problem?: string;
  /** The spool to put in now. */
  put?: LeftFilament;
  /** Leave it empty for now, to keep the order. */
  hold?: boolean;
}

export interface LeftoversView {
  printer_id: string;
  started_at: string;
  type: string;
  color: string;
  ending: boolean;
  printing: boolean;
  slots: LeftoversSlot[];
  next: LeftFilament[];
  linked: boolean;
}

type LeftoversContent = { unit: number; slot: number; filament?: LeftFilament };

export function getLeftovers(): Promise<LeftoversView[]> {
  return call('GET', '/api/leftovers');
}

export function startLeftovers(
  printerID: string,
  b: { type: string; color: string; profile_id: string; slots: LeftoversContent[]; next: LeftFilament[] },
): Promise<{ ok: boolean }> {
  return call('POST', `/api/printers/${encodeURIComponent(printerID)}/leftovers`, b);
}

export function changeLeftovers(
  printerID: string,
  b: { next?: LeftFilament[]; slot?: LeftoversContent },
): Promise<{ ok: boolean }> {
  return call('PATCH', `/api/printers/${encodeURIComponent(printerID)}/leftovers`, b);
}

export function endLeftovers(printerID: string): Promise<{ ok: boolean }> {
  return call('DELETE', `/api/printers/${encodeURIComponent(printerID)}/leftovers`);
}

/** Says which known spool is in a slot whose printer does not read its chip; '' takes it back. */
export function pickSpool(
  printerID: string,
  t: { unit: number; slot: number; ext_id?: number },
  spool: string,
): Promise<{ ok: boolean }> {
  return call('PUT', `/api/printers/${encodeURIComponent(printerID)}/slots/spool`, {
    unit: t.unit,
    slot: t.slot,
    ext_id: t.ext_id ?? 0,
    spool,
  });
}

export interface Stock {
  lines: StockLine[];
  unmatched: { material: string; color: string; used_g: number; prints: number }[];
  counts: FilamentCount[];
  writeoffs: FilamentWriteOff[];
}

export interface Work {
  prints: number;
  finished: number;
  rejected: number;
  failed: number;
  canceled: number;
  products: number; // of the series among the prints
  bad_products: number;
  hours: number;
  utilization: number; // percent of the period's time
  filament_g: number;
}

export interface Spend {
  currency: string;
  amount: number;
  orders: number;
}

export interface Report {
  month: string;
  from: string;
  to: string;
  hours: number;
  tasks_done: number;
  total: Work;
  printers: (Work & { id: string; label: string; name: string; model: string })[];
  materials: { material: string; color: string; grams: number }[];
  spend: Spend[];
  months: { month: string; tasks_done: number; work: Work; spend: Spend[] }[];
}

export function listPurchases(): Promise<Purchase[]> {
  return call('GET', '/api/manage/purchases');
}

export function savePurchase(p: Purchase): Promise<Purchase> {
  return p.id ? call('PUT', `/api/manage/purchases/${p.id}`, p) : call('POST', '/api/manage/purchases', p);
}

export function deletePurchase(id: number): Promise<{ ok: boolean }> {
  return call('DELETE', `/api/manage/purchases/${id}`);
}

export function getStock(): Promise<Stock> {
  return call('GET', '/api/manage/stock');
}

/** Filament something wants: color "" = any colour of the material. */
export interface StockNeed {
  key: string;
  material: string;
  color: string;
  g: number;
}
export interface StockCover {
  lines: (StockLine & { need_g: number; printing_g: number })[]; // stock lines the needs go to; left_g without what prints now
  needs: { key: string; line: number; any?: boolean; any_left_g?: number }[]; // line -1: none in stock
}

/** How the filament stock covers a list of needs (matched as prints are counted). */
export function stockCover(needs: StockNeed[]): Promise<StockCover> {
  return call('POST', '/api/manage/stock/cover', { needs });
}

export function addFilamentCount(c: { material: string; color: string; color_name: string; grams: number; note: string }): Promise<FilamentCount> {
  return call('POST', '/api/manage/stock/counts', c);
}

/** all: whatever is counted as left. */
export function writeOffFilament(
  w: Pick<FilamentWriteOff, 'material' | 'color' | 'reason' | 'note'> & { grams?: number; all?: boolean },
): Promise<FilamentWriteOff> {
  return call('POST', '/api/manage/stock/writeoffs', w);
}

export function deleteWriteOff(id: number): Promise<{ ok: boolean }> {
  return call('DELETE', `/api/manage/stock/writeoffs/${id}`);
}

export function deleteFilamentCount(id: number): Promise<{ ok: boolean }> {
  return call('DELETE', `/api/manage/stock/counts/${id}`);
}

// ---- Cost report ----

export interface CostSettings {
  currency: string;
  kwh_price: number;
  watts: Record<string, number>; // average power while printing, by printer model
  idle_watts: Record<string, number>; // power when on and not printing, by printer model
  filament_kg: number; // price per kg of filament no purchase prices
}

export interface FilamentPrice {
  material: string;
  color: string;
  color_name: string;
  per_kg: number;
  bought_g: number;
}

export interface CostSum {
  prints: number;
  good: number;
  failed: number;
  units: number; // good ones: the products of a series one by one, any other print is one
  bad_units: number;
  parts?: number; // good prints of only some things of a plate, in no units
  grams: number;
  hours: number;
  kwh: number;
  material: number;
  power: number;
  total: number;
  waste: number;
  per_good: number;
  guessed_g: number;
}

export interface CostFilament {
  material: string;
  color: string;
  grams: number;
  per_kg: number;
  cost: number;
  guessed: boolean;
}

export interface CostPrint extends CostSum {
  job_id: number;
  printer_id: string;
  label: string;
  model: string;
  name: string;
  end: string;
  result: string;
  rejected: boolean;
  photo_id?: number;
  filaments: CostFilament[];
  shared?: boolean; // other products were on the plate: the figures are its part
  metered?: boolean; // electricity from a meter reading of this print
}

/** What one good print of a plate cost, of a series one product (the failed ones shared in). */
export interface CostPlate {
  plate: number;
  name: string;
  prints: number;
  good: number;
  units: number;
  parts?: number;
  grams: number;
  hours: number;
  material: number;
  power: number;
  total: number;
}

/** What one copy of a variant costs: one good print of every plate. */
export interface CostCopy {
  grams: number;
  hours: number;
  material: number;
  power: number;
  total: number;
  plates: number;
  priced: number;
  copies: number;
}

export interface CostVariant {
  name: string;
  sum: CostSum;
  prints: CostPrint[];
  photo_id?: number;
  plates: CostPlate[];
  copy: CostCopy;
}

export interface CostProject {
  id: number;
  code: string;
  name: string;
  deleted: boolean;
  category: string;
  one_off: boolean;
  sum: CostSum;
  variants: CostVariant[];
  photo_id?: number;
}

export interface CostReport {
  from: string;
  to: string;
  settings: CostSettings;
  prices: FilamentPrice[];
  total: CostSum;
  projects: CostProject[];
  power: PrinterPower[];
  idle: IdlePower[];
  idle_kwh: number;
  idle_cost: number;
  idle_hours: number;
  with_idle: number;
  per_good_with_idle: number;
}

// ---- Printer power (meter readings) ----

export interface PowerReading {
  id: number;
  printer_id: string;
  kind: 'idle' | 'print';
  watts?: number;
  kwh?: number;
  job_id?: number;
  note: string;
  at: string;
  job_name?: string;
  job_start?: string;
  job_end?: string;
}

export interface PrinterPower {
  printer_id: string;
  label: string;
  name: string;
  model: string;
  idle_w: number;
  print_w: number;
  metered_kwh: number;
  metered_hours: number;
  metered_w: number; // average of the metered prints, 0 = none
  readings?: PowerReading[];
}

export interface IdlePower {
  printer_id: string;
  label: string;
  model: string;
  hours: number;
  watts: number;
  kwh: number;
  cost: number;
}

export interface PowerReport {
  printers: PrinterPower[];
  kwh_price: number;
  currency: string;
}

export function powerReport(): Promise<PowerReport> {
  return call('GET', '/api/manage/power');
}

export function addPowerReading(r: {
  printer_id: string;
  kind: 'print';
  kwh: number;
  job_id: number;
  note?: string;
}): Promise<PowerReading> {
  return call('POST', '/api/manage/power/readings', r);
}

export function deletePowerReading(id: number): Promise<{ ok: boolean }> {
  return call('DELETE', `/api/manage/power/readings/${id}`);
}

/** from/to: YYYY-MM-DD, both included; empty from = all prints. */
export function costReport(from: string, to: string): Promise<CostReport> {
  const q = new URLSearchParams();
  if (from) q.set('from', from);
  if (to) q.set('to', to);
  return call('GET', `/api/manage/cost?${q}`);
}

/** Only the fields given change. */
export function saveCostSettings(s: Partial<CostSettings>): Promise<CostSettings> {
  return call('PUT', '/api/manage/cost/settings', s);
}

export function getCostSettings(): Promise<CostSettings> {
  return call('GET', '/api/manage/cost/settings');
}

// ---- Filament use report ----

export interface FilamentLine {
  material: string;
  color: string;
  color_name: string;
  in_stock: boolean;
  left_g: number;
  weekly: number[];
  last7: number;
  last30: number;
  per_day: number;
  days_left?: number;
  run_out?: string;
  low: boolean;
}

export interface FilamentReport {
  weeks: string[]; // Monday of every week, oldest first
  pace_days: number;
  total: FilamentLine;
  lines: FilamentLine[];
}

export function filamentReport(weeks: number): Promise<FilamentReport> {
  return call('GET', `/api/manage/filament?weeks=${weeks}`);
}

// ---- Year calendar ----

export interface CalendarDay {
  date: string;
  good: number;
  failed: number;
  hours: number;
  grams: number;
}

export interface CalendarReport {
  year: number;
  printers: number;
  first: number;
  days: CalendarDay[];
}

export function calendarReport(year: number): Promise<CalendarReport> {
  return call('GET', `/api/manage/calendar?year=${year}`);
}

export function getReport(month = ''): Promise<Report> {
  return call('GET', `/api/manage/report${month ? `?month=${encodeURIComponent(month)}` : ''}`);
}

/** One hour of one printer in minutes: printing, waiting for the operator, off, unknown (server down), not yet. */
export type HourCell = [number, number, number, number, number];

export interface HoursReport {
  from: string; // YYYY-MM-DD, local
  days: number;
  printers: { id: string; label: string; name: string; model: string; cells: HourCell[] }[];
}

/** The printers' work hour by hour: `days` days from `from` ('' = ending today). */
export function getHours(days: number, from = ''): Promise<HoursReport> {
  return call('GET', `/api/manage/hours?days=${days}${from ? `&from=${encodeURIComponent(from)}` : ''}`);
}

/** The operator's tasks and the spool questions closed lately. */
export function operatorTasks(): Promise<OperatorOverview> {
  return call('GET', '/api/operator');
}

/** Hides an error a printer keeps reporting although nothing is to be done; it shows again when it comes back. */
export function hidePrinterError(printerID: string, code: string): Promise<{ ok: boolean }> {
  return call('POST', '/api/operator/errors/hide', { printer_id: printerID, code });
}

/** Says what the spool of a question is. */
export function answerSpool(id: number, a: SpoolAnswer): Promise<SpoolAsk> {
  return call('POST', `/api/operator/asks/${id}/answer`, a);
}

/** The printer maker's own filaments (Bambu system presets). */
/** Tells a printer what an AMS/CFS slot holds; a printing printer is told after the print (pending). */
export function setSlot(
  printerID: string,
  s: { unit: number; slot: number; profile_id: string; color: string; type?: string; label?: string },
): Promise<{ ok: boolean; confirmed?: boolean; pending?: boolean; message?: string }> {
  return call('POST', `/api/printers/${encodeURIComponent(printerID)}/slots`, s);
}

/** Has the AMS read the chip of the spool in a slot; answers after up to half a minute what the slot holds. */
export function readChip(printerID: string, unit: number, slot: number): Promise<{ tray: Tray }> {
  return call('POST', `/api/printers/${encodeURIComponent(printerID)}/slots/read`, { unit, slot });
}

/** Whether the farm asks for the chips by itself (after power-on, after a print with a new spool). */
export function getChipAuto(): Promise<{ on: boolean }> {
  return call('GET', '/api/chips/auto');
}

export function setChipAuto(on: boolean): Promise<{ ok: boolean }> {
  return call('PUT', '/api/chips/auto', { on });
}

/** Forgets a slot setting kept for after the print. */
export function dropPendingSlot(printerID: string, unit: number, slot: number): Promise<{ ok: boolean }> {
  return call('DELETE', `/api/printers/${encodeURIComponent(printerID)}/slots/pending?unit=${unit}&slot=${slot}`);
}

export function systemFilaments(): Promise<SystemFilament[]> {
  return call('GET', '/api/filaments');
}

// --- Reports: operator downtime, failures, slicer estimates ---

export interface PrinterDowntime {
  id: string;
  label: string;
  name: string;
  model: string;
  waits: number;
  wait_h: number;
  print_h: number;
  avg_min: number;
  median_min: number;
  max_min: number;
  share: number; // wait / (print + wait)
  by_how: Record<string, number>; // cleared, next, off, server
}

export interface DowntimeWait {
  printer_id: string;
  label: string;
  job_id: number;
  job: string;
  result: string;
  from: string;
  minutes: number;
  how: string;
}

export interface DowntimeReport {
  from: string;
  to: string;
  total: PrinterDowntime;
  printers: PrinterDowntime[];
  by_hour: number[]; // 24, wait hours
  by_weekday: number[]; // 7, Monday first
  longest: DowntimeWait[];
}

export interface FailSum {
  name: string;
  prints: number;
  good: number;
  failed: number;
  canceled: number;
  rejected: number;
  bad: number;
  units: number; // the products of a series one by one, any other print is one
  bad_units: number;
  rate: number; // bad units of all
  waste_g: number;
  waste_h: number;
}

export interface Failure {
  job_id: number;
  label: string;
  name: string;
  project: string;
  plate: string;
  end: string;
  kind: 'failed' | 'canceled' | 'rejected' | 'part'; // part: some products of a series
  pieces?: number; // on the plate of a series
  bad_pieces?: number;
  reason: string;
  progress: number;
  grams: number;
  hours: number;
  photo_id?: number;
}

export interface FailureReport {
  from: string;
  to: string;
  total: FailSum;
  not_started: number;
  unknown_bad: number; // copies found bad, printer not known
  printers: FailSum[];
  projects: FailSum[];
  materials: FailSum[];
  reasons: FailSum[];
  list: Failure[];
}

export interface Accuracy {
  name: string;
  model?: string;
  prints: number;
  est_h: number;
  real_h: number;
  ratio: number;
  median: number;
  low: number;
  high: number;
  printer_prints: number;
  printer_ratio: number;
  gram_prints: number;
  est_g: number;
  used_g: number;
  gram_ratio: number;
}

export interface EstimateJob {
  job_id: number;
  label: string;
  name: string;
  plate: string;
  end: string;
  est_min: number;
  real_min: number;
  ratio: number;
}

export interface EstimateReport {
  from: string;
  to: string;
  total: Accuracy;
  printers: Accuracy[];
  models: Accuracy[];
  jobs: EstimateJob[];
}

function periodQuery(from: string, to: string): string {
  const q = new URLSearchParams();
  if (from) q.set('from', from);
  if (to) q.set('to', to);
  return q.toString();
}

export function downtimeReport(from: string, to: string): Promise<DowntimeReport> {
  return call('GET', `/api/manage/downtime?${periodQuery(from, to)}`);
}

export function failureReport(from: string, to: string): Promise<FailureReport> {
  return call('GET', `/api/manage/failures?${periodQuery(from, to)}`);
}

export function estimateReport(from: string, to: string): Promise<EstimateReport> {
  return call('GET', `/api/manage/estimates?${periodQuery(from, to)}`);
}
