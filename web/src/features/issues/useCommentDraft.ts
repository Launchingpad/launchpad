import { useEffect, useRef, type Dispatch, type SetStateAction } from 'react';
import { useCommentDraftApi } from '../../api/queries';
import { addPendingDelete, draftWrittenAt, readDraft, takePendingDeletes } from '../../lib/drafts';
import { DraftSync, draftSyncSettledWithin } from '../../lib/draftSync';

/**
 * LAUN-351 (decisions-T113): the server copy of an unsent top-level comment, so it follows the person to another
 * device. The browser copy (lib/drafts.ts) stays the instant copy. Same rules as the issue draft (T62 #7, #8):
 * the save runs 1.5 s after the last change, a closing box or a hiding tab sends a waiting change, a sent or
 * emptied comment deletes the server copy, a failed save is silent (the browser copy stays), last write wins.
 * A delete that fails twice leaves a marker (`markerKey`) that the next open retries; until it works, the server
 * draft is not restored. At open, a server draft that is newer than the browser copy (or when the browser has
 * none) fills the box, unless the person has changed the box already.
 *
 * `key` is undefined for a reply or an edit: those keep nothing. The caller keys the component by issue
 * (`Activity.tsx`), so the state here never outlives its issue; the cleanup resets it anyway.
 */
export function useCommentDraftSync(
  issue: string,
  key: string | undefined,
  markerKey: string | undefined,
  text: string,
  setText: Dispatch<SetStateAction<string>>,
) {
  const api = useCommentDraftApi();
  const apiRef = useRef(api);
  apiRef.current = api;
  const markerRef = useRef(markerKey);
  markerRef.current = markerKey;
  const sync = useRef<DraftSync<{ body: string }>>();
  if (!sync.current) {
    sync.current = new DraftSync<{ body: string }>(
      { save: (i, b, o) => apiRef.current.save(i, b, o), remove: (i) => apiRef.current.remove(i) },
      () => undefined,
      (i) => addPendingDelete(markerRef.current, i),
    );
  }
  /** The server may hold a draft of this issue (the list showed one, or we sent a save). */
  const touched = useRef(false);
  /** The open-time list has been read (or failed). Until then an emptied box deletes anyway. */
  const listed = useRef(false);
  /** The person changed the box: a late server draft must not overwrite it. */
  const changed = useRef(false);
  /** The last text seen: an effect run with the same text (StrictMode, first mount) is not a change. */
  const seen = useRef(text);
  const textRef = useRef(text);
  textRef.current = text;

  // At open: retry the deletes that failed before, then read the server list once.
  useEffect(() => {
    if (!key) return;
    let live = true;
    const localAt = draftWrittenAt(key);
    const hadLocal = textRef.current.trim() !== '';
    for (const id of takePendingDeletes(markerRef.current)) sync.current!.removeOther(id);
    void draftSyncSettledWithin(2000)
      .then(() => api.list())
      .then((items) => {
        if (!live) return;
        listed.current = true;
        // A delete that failed again left its marker: that draft is a sent comment, not to be restored.
        if ((readDraft<string[]>(markerRef.current) ?? []).includes(issue)) return;
        const d = items.find((x) => x.issue === issue);
        if (!d) return;
        touched.current = true;
        if (changed.current) return;
        if (!hadLocal || localAt === undefined || Date.parse(d.updatedAt) > localAt) {
          sync.current!.lastSent = JSON.stringify({ body: d.body });
          setText(d.body);
        } else if (d.body === textRef.current) {
          sync.current!.lastSent = JSON.stringify({ body: d.body });
        }
      })
      .catch(() => {
        if (live) listed.current = true;
      });
    return () => {
      live = false;
      touched.current = false;
      listed.current = false;
      changed.current = false;
    };
    // Once per box: the key names the issue.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [key, issue]);

  // Each change: plan a save, or delete the server copy when the box is empty.
  useEffect(() => {
    if (text === seen.current) return;
    seen.current = text;
    if (!key) return;
    if (text.trim()) {
      changed.current = true;
      touched.current = true;
      sync.current!.schedule(issue, { body: text });
    } else {
      changed.current = true;
      // Emptied before the list was read: the server may hold a draft, so delete it (404 counts as gone).
      if (touched.current || !listed.current) sync.current!.remove(issue);
      touched.current = false;
    }
  }, [key, issue, text]);

  // A closing box or a hiding tab sends what waits.
  useEffect(() => {
    if (!key) return;
    const s = sync.current!;
    const hide = () => {
      if (document.visibilityState === 'hidden') s.flush(true);
    };
    const pagehide = () => s.flush(true);
    document.addEventListener('visibilitychange', hide);
    window.addEventListener('pagehide', pagehide);
    return () => {
      document.removeEventListener('visibilitychange', hide);
      window.removeEventListener('pagehide', pagehide);
      s.flush();
    };
  }, [key]);

  return {
    /** The comment was sent: the server copy goes. */
    sent: () => {
      if (!key) return;
      changed.current = true;
      if (touched.current || !listed.current) sync.current!.remove(issue);
      touched.current = false;
    },
  };
}
