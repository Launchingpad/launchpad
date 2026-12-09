import { useCallback, useEffect, useSyncExternalStore } from 'react';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { keys } from '../../api/keys';
import { useOrgSlug } from '../../api/org';
import { client, unwrap } from '../../api/client';
import { errorMessage } from '../../api/errors';
import { useMyPreferences } from '../../api/queries';
import type { Session, UserPreferences } from '../../api/types';
import { useToast } from '../../ui/Toast';
import { withPrefs } from '../../lib/prefs';
import { DEFAULT_PREFS, normalizePrefs, parsePrefs, prefsKey, type InboxPrefs } from './inboxModel';

// LAUN-294 (decisions-T82 #1): the inbox display options, kept on this device per org and person.
// LAUN-362 (decisions-T133): they are also kept on the server (`inboxPrefs` of /me/preferences), so they follow the
// person. The server copy wins when it exists; the device copy shows at once and is what a person with no server
// copy has (it is sent once, then).

const listeners = new Set<() => void>();
// Values the store refused (full or blocked): kept for this page's life, so the choice still applies.
const memory = new Map<string, InboxPrefs>();
const cache = new Map<string, { raw: string | null; value: InboxPrefs }>();

function read(key: string): InboxPrefs {
  const held = memory.get(key);
  if (held) return held;
  let raw: string | null = null;
  try {
    raw = localStorage.getItem(key);
  } catch {
    /* storage blocked: the defaults */
  }
  const hit = cache.get(key);
  if (hit && hit.raw === raw) return hit.value;
  const value = parsePrefs(raw);
  cache.set(key, { raw, value });
  return value;
}

function subscribe(fn: () => void) {
  listeners.add(fn);
  window.addEventListener('storage', fn);
  return () => {
    listeners.delete(fn);
    window.removeEventListener('storage', fn);
  };
}

// People whose device copy was already sent to the server in this page load.
const pushed = new Set<string>();
// The writes of this page load, numbered in click order: only the answer to the latest one may change the cache,
// so two quick choices never flip back to the first (the same rule as the theme, LAUN-235).
const writes = { latest: 0 };
// A choice made before the server copy loaded: it is merged into that copy, then sent (LAUN-362 review).
let waiting: Partial<InboxPrefs> | undefined;

export function useInboxPrefs(): [InboxPrefs, (patch: Partial<InboxPrefs>) => void] {
  const org = useOrgSlug();
  const qc = useQueryClient();
  const toast = useToast();
  const user = qc.getQueryData<Session | null>(keys.session)?.user.id ?? 'anon';
  const key = prefsKey(org, user);
  const device = useSyncExternalStore(
    subscribe,
    () => read(key),
    () => DEFAULT_PREFS,
  );
  const server = useMyPreferences();
  const stored = server.data?.inboxPrefs;
  const prefs = stored ? normalizePrefs(stored) : device;
  const save = useMutation({
    scope: { id: 'my-preferences' },
    mutationFn: ({ value }: { value: InboxPrefs; seq: number }) =>
      unwrap(client.PUT('/api/v1/me/preferences', { body: { inboxPrefs: value } })),
    onSuccess: (answer, { seq }) => {
      if (seq !== writes.latest) return; // a newer choice is on its way: its answer decides
      qc.setQueryData<UserPreferences>(keys.myPreferences, (old) =>
        withPrefs(old, { inboxPrefs: answer.inboxPrefs }),
      );
    },
    onError: (e) =>
      toast.show(`Could not save the display options on the server: ${errorMessage(e)}`, { kind: 'error' }),
  });
  const { mutate } = save;
  const send = useCallback((value: InboxPrefs) => mutate({ value, seq: ++writes.latest }), [mutate]);
  const loaded = server.isSuccess;
  const hasServerCopy = !!stored;
  useEffect(() => {
    if (!loaded || user === 'anon') return;
    if (waiting) {
      // A choice made while the server copy was loading: build on that copy (or the device copy) and send it.
      const base = hasServerCopy ? normalizePrefs(stored) : read(key);
      const next = { ...base, ...waiting };
      waiting = undefined;
      pushed.add(user);
      qc.setQueryData<UserPreferences>(keys.myPreferences, (old) => withPrefs(old, { inboxPrefs: next }));
      send(next);
      return;
    }
    if (hasServerCopy || pushed.has(user)) return;
    // Options on this device and none on the server: send them once, so the other devices get them.
    pushed.add(user);
    let raw: string | null = null;
    try {
      raw = localStorage.getItem(key);
    } catch {
      /* blocked: nothing to send */
    }
    if (raw) send(parsePrefs(raw));
  }, [loaded, hasServerCopy, stored, user, key, qc, send]);
  const set = useCallback(
    (patch: Partial<InboxPrefs>) => {
      const cached = qc.getQueryData<UserPreferences>(keys.myPreferences);
      const current = cached?.inboxPrefs ? normalizePrefs(cached.inboxPrefs) : read(key);
      const next = { ...current, ...patch };
      try {
        localStorage.setItem(key, JSON.stringify(next));
        memory.delete(key);
        cache.set(key, { raw: JSON.stringify(next), value: next });
      } catch {
        memory.set(key, next); // a full or blocked store: the choice lasts until reload
      }
      listeners.forEach((f) => f());
      if (cached) {
        qc.setQueryData<UserPreferences>(keys.myPreferences, (old) => withPrefs(old, { inboxPrefs: next }));
        pushed.add(user);
        send(next);
      } else {
        // The server copy is not loaded yet: hold the write, so it builds on that copy.
        waiting = { ...waiting, ...patch };
      }
    },
    [key, qc, send, user],
  );
  return [prefs, set];
}

/** For tests: forget values held in memory. */
export function resetInboxPrefsMemory(): void {
  pushed.clear();
  waiting = undefined;
  memory.clear();
  cache.clear();
}
