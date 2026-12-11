// The farm's build plates (each physical plate), shared by every plate picker.
// Read once and again at most every 15 s, or right after a change.
import { listPlateUnits } from './api';
import type { PlateUnitView } from './types';

export const plateUnits = $state<{ list: PlateUnitView[] }>({ list: [] });

let loadedAt = 0;
let loading: Promise<void> | null = null;

export function loadPlateUnits(force = false): Promise<void> {
  if (!force && (loading || Date.now() - loadedAt < 15000)) return loading ?? Promise.resolve();
  loading = listPlateUnits()
    .then((r) => {
      plateUnits.list = r.units;
      loadedAt = Date.now();
    })
    .catch(() => {})
    .finally(() => (loading = null));
  return loading;
}
