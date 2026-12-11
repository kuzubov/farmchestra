// The camera viewer: one window for the whole app, opened from any printer.
import type { Status } from './types';

export const camera = $state<{ printer: Status | null; live: boolean; n: number }>({ printer: null, live: false, n: 0 });

/** Shows one snapshot (live = false) or the live view of a printer's camera. */
export function openCamera(p: Status, live: boolean) {
  camera.printer = p;
  camera.live = live;
  camera.n++;
}

export function closeCamera() {
  camera.printer = null;
}
