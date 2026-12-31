// Mirrors the JSON produced by the Go server (internal/printer).

export type State =
  | 'unknown'
  | 'offline'
  | 'idle'
  | 'preparing'
  | 'printing'
  | 'paused'
  | 'finished'
  | 'failed'
  | 'calibrating';

/** A print waiting to be taken off the bed (set by the server). */
export interface BedJob {
  job_id: number;
  name: string;
  result: 'finished' | 'failed' | 'canceled' | string;
  since: string;
  printer_reason?: string;
  pieces?: number; // serial print: pieces on the plate
  good?: number; // good ones counted so far
  kinds?: { name: string; pieces: number; good: number }[]; // several kinds of product on the plate
}

export interface Tray {
  unit: number; // AMS/CFS unit id, -1 = external spool
  slot: number;
  ext_id?: number; // external spool: the printer's own id
  extruder: number;
  empty: boolean;
  /** Filament sensed in the slot, but the printer does not know what it is. */
  unidentified?: boolean;
  /** A spool without a tag was put in and nobody has said what it is: the shown type may be the slot's old one. */
  unverified?: boolean;
  /** Group of spools the printer switches between by itself when one runs out (1, 2, ...); absent = not linked. */
  linked?: number;
  /** The AMS is still taking in a spool just put in. */
  reading?: boolean;
  type?: string;
  brand?: string;
  color?: string; // RRGGBB
  colors?: string[];
  remain_pct: number;
  remain_g: number;
  rfid: boolean;
  active: boolean;
  profile_id?: string;
  product_id?: string;
  spool_uuid?: string;
  weight_g?: number;
  length_m?: number;
  diameter?: number;
  nozzle_min?: number;
  nozzle_max?: number;
  /** What the farm itself knows of the spool in the slot; absent for a spool without a chip that nobody named. */
  spool?: SlotSpool;
}

export interface SlotSpool {
  uuid: string; // '' = no chip
  /** Left by the farm's count; absent while not known. */
  left_g?: number;
  /** Counted as new, but an AMS measured much less on it at first. */
  guess?: boolean;
  /** A person said which spool it is. */
  picked?: boolean;
  /** It ran out before and is in a slot again. */
  empty?: boolean;
  /** Leftovers mode: the printer was told another colour; this is what is really in the slot (no color: any leftover). */
  told?: boolean;
  type?: string;
  color?: string;
  name?: string;
}

export interface AMSUnit {
  id: number;
  name?: string;
  serial?: string;
  firmware?: string;
  extruder: number;
  humidity: number;
  temp: number;
}

export interface Extruder {
  id: number;
  label?: string;
  temp: number;
  target: number;
  nozzle_diameter?: number;
  nozzle_type?: string;
}

/** A nozzle a person put on a printer extruder, with the work done while on. */
export interface Nozzle {
  id: number;
  printer_id: string;
  extruder: number;
  diameter: number;
  type: string;
  note?: string;
  limit_h: number; // 0 = no countdown
  limit_kg: number;
  installed_at: string;
  removed_at?: string;
  prints: number;
  print_s: number;
  used_g: number;
  wear_g: number; // used_g with hard-wearing filaments counted several times (wear rules)
  used_m: number;
  used_m_approx?: boolean;
  purchase_item_id?: number; // the purchase line it came from
}

export interface Status {
  id: string;
  label: string;
  name: string;
  brand: string;
  model: string;
  host: string;
  serial?: string;
  mac?: string;
  product_name?: string;
  firmware?: string;
  online: boolean;
  state: State;
  raw_state?: string;
  job?: string;
  progress: number;
  progress_exact: number;
  progress_rate: number;
  layer: number;
  total_layers: number;
  remaining_min: number;
  nozzle_temp: number;
  nozzle_target: number;
  bed_temp: number;
  bed_target: number;
  chamber_temp: number;
  extruders: Extruder[];
  ams: AMSUnit[];
  trays: Tray[];
  errors: HMSError[];
  print_error?: string;
  print_error_text?: string;
  print_error_level?: Level;
  wifi?: string;
  light?: '' | 'on' | 'off';
  storage_state?: '' | 'ok' | 'none' | 'abnormal' | 'readonly';
  storage?: StorageUsage;
  storage_task?: StorageTask;
  recording?: '' | 'on' | 'off';
  recording_mode?: 'off' | 'once' | 'always';
  stage?: string;
  resuming?: boolean; // still paused, but already heating and feeding for the print
  bed_job?: BedJob;
  plate?: PlateState;
  plate_code?: string;
  reads_plate?: boolean;
  /** The printer can look whether something is still on its bed. */
  sees_bed?: boolean;
  camera_plate?: boolean;
  transfer_rate?: number;
  file?: string;
  offline_since?: string; // offline printer: when it was last seen online
  job_plate?: { plate: number; name?: string }; // the slicer project plate being printed
  updated_at: string;
  // client side: when this status was received (ms)
  _recv?: number;
}

/** The build plate the farm believes is on a printer. */
export interface PlateState {
  type: string;
  source: 'manual' | 'printer' | 'camera';
  code?: string;
  at: string;
  /** The plate itself (one of the farm's plates), its name and side up; absent = not known. */
  unit?: number;
  unit_name?: string;
  side?: number;
  unit_how?: 'manual' | 'only' | 'kept' | 'mark';
}

/** One physical build plate of the farm. */
export interface PlateUnit {
  id: number;
  type: string;
  name: string;
  mark?: string;
  sides: number;
  home_printer?: string;
  last_side?: number;
  added_at: string;
  retired_at?: string;
  retire_reason?: string;
  note?: string;
  purchase_item_id?: number; // the purchase line it came from
}

/** What one side of a plate (side 0 = not known), or the whole plate, printed. */
export interface PlateSideUse {
  side: number;
  prints: number;
  finished: number;
  failed: number;
  hours: number;
  grams: Record<string, number>;
}

export interface PlateUnitView extends PlateUnit {
  type_name: string;
  use?: { total: PlateSideUse; sides: PlateSideUse[]; printers: string[]; first_at?: string; last_at?: string };
  on_printer?: string;
  on_side?: number;
}

/** How long the thrown away plates of a type lasted (averages). */
export interface PlateTypeLife {
  type: string;
  type_name: string;
  retired: number;
  prints: number;
  hours: number;
  days: number;
}

/** A kind of build plate. */
export interface PlateType {
  id: string;
  name: string;
  slicer: string;
  key: string;
  codes?: string[];
  blue: boolean;
  common: boolean;
}

export interface StorageUsage {
  total: number; // -1 = not reported by the printer
  used: number;
  free: number; // -1 = unknown
  files: number;
  categories: { id: string; bytes: number; files: number }[];
  scanned_at: string;
  error?: string;
}

export interface StorageTask {
  kind: string;
  title: string;
  total: number;
  done: number;
  failed: number;
  bytes: number;
  total_bytes: number;
  current?: string;
  error?: string;
  started_at: string;
  finished_at?: string;
}

export interface Media {
  id: number;
  printer_id: string;
  job_id?: number;
  kind: string;
  name: string;
  source: string;
  path: string; // inside the media folder
  size: number;
  created_at: string;
}

export interface Job {
  id: number;
  printer_id: string;
  name: string;
  file: string;
  started_at: string;
  ended_at?: string;
  result: string;
  cleanup: string;
  media: Media[];
  project_id?: number;
  project_file_id?: number;
  project_run?: number;
  timelapse?: boolean;
  stop_reason?: string;
  printer_reason?: string;
  rejected_at?: string; // a person found the finished print bad
  reject_reason?: string;
  bad_parts?: BadParts[]; // things of it found bad; the rest is good
  // farm: sent by the farm; direct: started at the printer or from a slicer.
  source: 'farm' | 'direct' | '';
  start_unseen?: boolean; // already running when the server first saw the printer
  start_estimated?: boolean; // that start is worked out from the printer's progress
  end_unseen?: boolean; // ended while the server did not see the printer
  end_estimated?: boolean; // ended while the server was off: end time and filament from the slicer
}

export interface FileEntry {
  path: string;
  name: string;
  dir: boolean;
  size: number;
  modified: string;
  category: string;
  protected?: boolean;
}

export type Level = 'critical' | 'warning' | 'info' | 'ignore';

export interface HMSError {
  code: string;
  text?: string;
  level?: Level;
  url?: string;
  note?: string;
  /** A person looked at the printer after this error and found it fit. */
  checked?: boolean;
}

export interface HMSRule {
  code: string;
  level: Level;
  note: string;
  updated_at: string;
}

export interface FarmEvent {
  id?: number;
  printer_id: string;
  time: string;
  kind: string;
  message: string;
  data?: Record<string, unknown>;
}

export type Action = 'pause' | 'resume' | 'stop' | 'light_on' | 'light_off' | 'identify';

/** A printer found on the network by a scan. */
export interface Candidate {
  brand: 'bambu' | 'klipper';
  host: string;
  serial?: string;
  model?: string;
  name?: string;
  firmware?: string;
  mac?: string;
  mode?: string;
  printer_id?: string;
  label?: string;
  /** Old address of a farm printer found here; the server has told it to reconnect. */
  moved_from?: string;
}

/** Result of trying a Bambu access code on one printer. */
export interface CodeAttempt {
  host: string;
  serial?: string;
  model?: string;
  result: 'ok' | 'wrong_code' | 'unreachable' | 'error';
  error?: string;
  printer_id?: string;
  label?: string;
}

/** A question to the operator about the spool in one slot. */
export interface SpoolAsk {
  id: number;
  printer_id: string;
  unit: number;
  slot: number;
  ext_id?: number;
  slot_name: string;
  job_id?: number; // -1: during a print without a farm record
  reason: 'runout' | 'changed';
  created_at: string;
  prev_type?: string;
  prev_brand?: string;
  prev_color?: string;
  prev_profile?: string;
  answer?: 'same' | 'other' | 'default';
  answered_at?: string;
  type?: string;
  brand?: string;
  color?: string;
  profile_id?: string;
  closed_at?: string;
}

export interface OperatorTask {
  id: string;
  kind: 'stopped' | 'bed' | 'error' | 'spool' | 'load' | 'service';
  level: 'critical' | 'warning' | 'notice' | 'info';
  printer_id: string;
  since: string;
  reason?: string;
  code?: string; // the printer's code of the error (kind 'error'): it can be hidden
  runout?: boolean;
  // The farm resumes this print itself once the spool is in.
  auto?: { state: 'wait' | 'soon' | 'resuming' | 'failed'; note?: string };
  slot?: { unit: number; slot: number; ext_id?: number; name: string };
  ask?: SpoolAsk;
  bed?: BedJob;
  load?: import('./api').LoadCall; // kind 'load': the spools to put in
  service?: import('./api').ServiceOrder; // kind 'service': the service planned for today
}

export interface OperatorOverview {
  tasks: OperatorTask[];
  done: SpoolAsk[];
  pending?: PendingSlot[]; // slot settings waiting for the print to end
}

/** A slot description set while the printer printed: told to it when the print is over. */
export interface PendingSlot {
  printer_id: string;
  unit: number;
  slot: number;
  type: string;
  color: string;
  profile_id: string;
  label: string;
  at: string;
}

export interface SystemFilament {
  id: string;
  name: string;
  type: string;
  nozzle_min: number;
  nozzle_max: number;
}

export interface SpoolAnswer {
  same?: boolean;
  profile_id?: string;
  type?: string;
  brand?: string;
  color?: string;
}

/** Things on the plate of a print found bad at one time. */
export interface BadParts {
  id: number;
  job_id: number;
  at: string;
  reason: string;
  parts: { key: string; label: string }[];
  share: number;
  plate?: number; // the plate of the task that prints them again
}
