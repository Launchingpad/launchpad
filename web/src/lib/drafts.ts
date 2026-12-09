import type { IssueDraft as SavedDraft, IssueDraftInput } from '../api/types';

// LAUN-266: local drafts. An unsent new issue and an unsent top-level comment are kept in this browser's
// localStorage, per person and org (and per issue for a comment), so a closed dialog or a reload loses nothing.
// The server keeps a second copy (`/me/drafts`, decisions-T62) so a draft follows the person to another device;
// this local one is the instant, offline copy. A draft holds only what the person typed or picked: text, names, ids. No token, no CSRF value, no file (a
// File cannot be stored). Nothing goes to the server and nothing is logged. `clearAllDrafts` runs at sign-out
// (`useClearSignedIn`), so the next person on the browser finds none. A draft older than `DRAFT_MAX_AGE_MS` is
// dropped when read. Storage that is off or full is ignored: a draft is a convenience, never a requirement.

export const DRAFT_PREFIX = 'lp.draft.';
export const DRAFT_MAX_AGE_MS = 30 * 24 * 60 * 60 * 1000;

/** The new-issue fields that are kept. Names and ids as the form holds them. */
export interface IssueDraft {
  /** The id of the saved copy on the server (LAUN-266 step two); the same draft keeps one id. */
  id?: string;
  title: string;
  description: string;
  team?: string;
  state?: string;
  priority?: number;
  assignee?: string;
  labels?: string[];
  parent?: string;
  project?: string;
  cycle?: string;
  dueDate?: string;
  estimate?: string;
}

interface Stored<T> {
  at: number;
  v: T;
}

export const issueDraftKey = (userId: string, org: string) => `${DRAFT_PREFIX}issue.${userId}.${org}`;
export const commentDraftKey = (userId: string, org: string, issue: string) =>
  `${DRAFT_PREFIX}comment.${userId}.${org}.${issue}`;

export function readDraft<T>(key: string | undefined, now = Date.now()): T | undefined {
  if (!key) return undefined;
  try {
    const raw = localStorage.getItem(key);
    if (!raw) return undefined;
    const s = JSON.parse(raw) as Stored<T>;
    if (!s || typeof s.at !== 'number' || now - s.at > DRAFT_MAX_AGE_MS || s.v == null) {
      localStorage.removeItem(key);
      return undefined;
    }
    return s.v;
  } catch {
    return undefined;
  }
}

/** When a stored draft was last written (ms), or undefined. Does not remove an old one. */
export function draftWrittenAt(key: string | undefined): number | undefined {
  if (!key) return undefined;
  try {
    const raw = localStorage.getItem(key);
    const s = raw ? (JSON.parse(raw) as Stored<unknown>) : undefined;
    return typeof s?.at === 'number' ? s.at : undefined;
  } catch {
    return undefined;
  }
}

export function writeDraft<T>(key: string | undefined, v: T, now = Date.now()): void {
  if (!key) return;
  try {
    localStorage.setItem(key, JSON.stringify({ at: now, v } satisfies Stored<T>));
  } catch {
    /* storage off or full */
  }
}

export function removeDraft(key: string | undefined): void {
  if (!key) return;
  try {
    localStorage.removeItem(key);
  } catch {
    /* storage off */
  }
}

/** Sign-out: every draft of every person and org in this browser. */
export function clearAllDrafts(): void {
  try {
    const gone: string[] = [];
    for (let i = 0; i < localStorage.length; i++) {
      const k = localStorage.key(i);
      if (k?.startsWith(DRAFT_PREFIX)) gone.push(k);
    }
    for (const k of gone) localStorage.removeItem(k);
  } catch {
    /* storage off */
  }
}

/** A draft worth keeping has text. Properties alone are a fresh form. */
export const issueDraftEmpty = (d: IssueDraft) => !d.title.trim() && !d.description.trim();

/** When the draft was last stored on the server (its `updatedAt` as the server wrote it), kept with the local copy. */
export interface SyncedDraft extends IssueDraft {
  serverAt?: string;
  /** The server body (as JSON) last confirmed stored: a different body is still to be sent. */
  sent?: string;
}

/** LAUN-351: issue identifiers whose comment draft delete failed after the comment was sent: tried again at the next open. */
export const pendingCommentDeleteKey = (userId: string, org: string) =>
  `${DRAFT_PREFIX}cdel.${userId}.${org}`;

/** Ids of server drafts whose delete failed after the issue was created: tried again at the next open. */
export const pendingDeleteKey = (userId: string, org: string) => `${DRAFT_PREFIX}del.${userId}.${org}`;
export function addPendingDelete(key: string | undefined, id: string): void {
  const cur = readDraft<string[]>(key) ?? [];
  if (!cur.includes(id)) writeDraft(key, [...cur, id].slice(-20));
}
export function takePendingDeletes(key: string | undefined): string[] {
  const cur = readDraft<string[]>(key) ?? [];
  removeDraft(key);
  return cur;
}

/** The local form of a draft saved on the server. */
export function fromSaved(sd: SavedDraft): SyncedDraft {
  return {
    id: sd.id,
    title: sd.title,
    description: sd.description,
    team: sd.team ?? undefined,
    state: sd.status ?? undefined,
    priority: sd.priority || undefined,
    assignee: sd.assignee ?? undefined,
    labels: sd.labels.length ? sd.labels : undefined,
    dueDate: sd.dueDate ?? undefined,
    estimate: sd.estimate != null ? String(sd.estimate) : undefined,
  };
}

/** The server body of a local draft. */
export function toInput(d: IssueDraft): IssueDraftInput {
  const est =
    d.estimate && /^\d+$/.test(d.estimate) && Number(d.estimate) <= 1000 ? Number(d.estimate) : null;
  return {
    team: d.team ?? null,
    title: d.title,
    description: d.description,
    status: d.state ?? null,
    priority: d.priority ?? 0,
    assignee: d.assignee ?? null,
    labels: d.labels ?? [],
    dueDate: d.dueDate || null,
    estimate: est,
  };
}
