import { useSyncExternalStore } from 'react';

// LAUN-267: the "Create several issues" dialog has its own tiny store, so the New issue dialog and its context
// stay untouched (LAUN-266 changes them).

export interface BulkDefaults {
  team?: string;
  /** Identifier of the issue the new issues are sub-issues of. */
  parent?: string;
  /** Text the box starts with (the unchecked checklist lines of a description). */
  text?: string;
}

let current: BulkDefaults | null = null;
const listeners = new Set<() => void>();
const emit = () => listeners.forEach((l) => l());

export function openBulkCreate(d: BulkDefaults = {}) {
  current = d;
  emit();
}
export function closeBulkCreate() {
  current = null;
  emit();
}
export function useBulkCreateOpen(): BulkDefaults | null {
  return useSyncExternalStore(
    (l) => {
      listeners.add(l);
      return () => listeners.delete(l);
    },
    () => current,
  );
}
