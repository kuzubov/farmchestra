export type ToastKind = 'ok' | 'warn' | 'error';

export interface Toast {
  id: number;
  kind: ToastKind;
  text: string;
  /** target: the id of the element the toast is about; a tap scrolls to it. */
  target?: string;
}

let next = 1;

export const toasts = $state<Toast[]>([]);

export function toast(kind: ToastKind, text: string, ms = 4000, target?: string) {
  const id = next++;
  toasts.push({ id, kind, text, target });
  setTimeout(() => dismiss(id), ms);
}

/** Takes a toast away before its time. */
export function dismiss(id: number) {
  const i = toasts.findIndex((t) => t.id === id);
  if (i >= 0) toasts.splice(i, 1);
}
