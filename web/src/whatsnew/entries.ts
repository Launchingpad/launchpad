import raw from './entries.json';

/** One deploy's note (LAUN-213, decisions-T52-whats-new.md). */
export interface WhatsNewEntry {
  /** Stable id: a date and a slug, a-z 0-9 . _ - (the server checks the same pattern). */
  id: string;
  /** ISO date of the deploy. */
  date: string;
  title: string;
  /** A few short lines. Plain text. */
  lines: string[];
  /** Optional link to the docs. */
  link?: string;
}

/** Newest first. Edited in `entries.json`, reviewed in the same MR as the change. */
export const entries: WhatsNewEntry[] = raw as WhatsNewEntry[];

/**
 * The entries the person has not seen: those before `seenId` in the newest-first list. No mark, or a mark
 * that is not in the list, means all of them.
 */
export function unseenEntries(list: WhatsNewEntry[], seenId: string | undefined): WhatsNewEntry[] {
  const i = seenId ? list.findIndex((e) => e.id === seenId) : -1;
  return i < 0 ? list : list.slice(0, i);
}
