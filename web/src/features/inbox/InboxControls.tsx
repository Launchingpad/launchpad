import {
  counts,
  INBOX_FILTERS,
  useDeleteRead,
  useReadAll,
  useUnreadCount,
  useUpdateNotification,
  type InboxFilter,
} from '../../api/notifications';
import { Dialog } from '../../ui/Dialog';
import type { InboxNotification } from '../../api/types';
import { useEffect, useId, useRef, useState, type RefObject } from 'react';
import {
  badgeText,
  BADGE_LABEL,
  FILTER_LABEL,
  GROUP_LABEL,
  KIND_LABEL,
  KINDS,
  SCOPE_LABEL,
  type BadgeMode,
  type GroupBy,
  type InboxPrefs,
  type Scope,
} from './inboxModel';
import { useInboxPrefs } from './prefs';
import ui from '../../styles/ui.module.css';
import styles from './inbox.module.css';

export function FilterTabs({
  value,
  onChange,
  filters = INBOX_FILTERS,
}: {
  value: InboxFilter;
  onChange: (f: InboxFilter) => void;
  filters?: InboxFilter[];
}) {
  return (
    <div className={styles.tabs} role="group" aria-label="Show">
      {filters.map((f) => (
        <button
          key={f}
          type="button"
          className={`${styles.tab} ${f === value ? styles.tabOn : ''}`}
          aria-pressed={f === value}
          onClick={() => onChange(f)}
        >
          {FILTER_LABEL[f]}
        </button>
      ))}
    </div>
  );
}

/**
 * Mark read the rows the person sees. With no scope or search that is everything up to the newest loaded row (one
 * call; the API needs `before`, decisions-T13 #27). With the Priority scope or a search it is the shown rows, one by
 * one, so a hidden row is never read by surprise (decisions-T82 #12).
 */
export function useMarkShownRead(loaded: InboxNotification[], shown: InboxNotification[], filtered: boolean) {
  const readAll = useReadAll();
  const update = useUpdateNotification();
  const unread = (filtered ? shown : loaded).some(counts);
  return {
    unread,
    pending: readAll.isPending,
    run: () => {
      if (!unread || readAll.isPending) return;
      if (!filtered) {
        if (loaded[0]) readAll.mutate(loaded[0].createdAt);
        return;
      }
      for (const n of shown) if (counts(n)) update.mutate({ id: n.id, read: true });
    },
  };
}

export function MarkAllRead({
  rows,
  shown = rows,
  filtered = false,
}: {
  rows: InboxNotification[];
  shown?: InboxNotification[];
  filtered?: boolean;
}) {
  const m = useMarkShownRead(rows, shown, filtered);
  return (
    <button
      type="button"
      className={`${ui.btn} ${styles.markAll}`}
      disabled={!m.unread || m.pending}
      onClick={m.run}
    >
      {filtered ? 'Mark shown as read' : 'Mark all as read'}
    </button>
  );
}

/**
 * Delete the read rows up to the newest loaded row (LAUN-293). It cannot be undone, so a dialog asks first.
 * It sits beside Mark all as read.
 */
export function DeleteRead({ rows }: { rows: InboxNotification[] }) {
  const del = useDeleteRead();
  const [ask, setAsk] = useState(false);
  const newest = rows[0];
  // The newest loaded row by time, not by place: a row that came back from a snooze is at the top with its new time.
  const before = rows.reduce<string | undefined>(
    (m, r) => (!m || r.createdAt > m ? r.createdAt : m),
    undefined,
  );
  const hasRead = rows.some((r) => r.readAt !== null && !r.snoozedUntil);
  return (
    <>
      <button
        type="button"
        className={`${ui.btn} ${styles.markAll}`}
        disabled={!newest || !hasRead || del.isPending}
        onClick={() => setAsk(true)}
      >
        Delete read
      </button>
      {ask && (
        <Dialog
          title="Delete read notifications"
          onClose={() => setAsk(false)}
          width={380}
          footer={
            <>
              <button type="button" className={ui.btn} onClick={() => setAsk(false)}>
                Cancel
              </button>
              <button
                type="button"
                className={`${ui.btn} ${ui.primary}`}
                onClick={() => {
                  setAsk(false);
                  if (before) del.mutate(before);
                }}
              >
                Delete
              </button>
            </>
          }
        >
          <p>This deletes every read notification, archived ones too. You cannot undo it.</p>
        </Dialog>
      )}
    </>
  );
}

/** The unread number, or nothing at 0. The words are for screen readers; the digits are for eyes. */
export function UnreadBadge({ className }: { className?: string }) {
  const q = useUnreadCount();
  const [prefs] = useInboxPrefs();
  const n = q.data?.count ?? 0;
  if (n <= 0 || prefs.badge === 'off') return null;
  const dot = prefs.badge === 'dot';
  return (
    <span
      className={`${styles.badge} ${dot ? styles.badgeDot : ''} ${className ?? ''}`}
      data-testid="unread-badge"
    >
      {!dot && <span aria-hidden="true">{badgeText(n)}</span>}
      <span className="sr-only">{n} unread</span>
    </span>
  );
}

/** LAUN-294: Priority or All activity. The Priority rule is in the display options (decisions-T82 #3, #4). */
export function ScopeTabs({ value, onChange }: { value: Scope; onChange: (s: Scope) => void }) {
  return (
    <div className={styles.tabs} role="group" aria-label="Scope">
      {(['priority', 'all'] as Scope[]).map((s) => (
        <button
          key={s}
          type="button"
          className={`${styles.tab} ${s === value ? styles.tabOn : ''}`}
          aria-pressed={s === value}
          onClick={() => onChange(s)}
        >
          {SCOPE_LABEL[s]}
        </button>
      ))}
    </div>
  );
}

/** Quick search. The server looks at every page; the loaded rows narrow at once. Esc clears the words; Esc on an empty box leaves it. */
export function InboxSearch({
  value,
  onChange,
  inputRef,
}: {
  value: string;
  onChange: (v: string) => void;
  inputRef: RefObject<HTMLInputElement>;
}) {
  return (
    <input
      ref={inputRef}
      type="search"
      className={styles.search}
      placeholder="Search the inbox"
      aria-label="Search the inbox"
      value={value}
      onChange={(e) => onChange(e.target.value)}
      onKeyDown={(e) => {
        if (e.key !== 'Escape') return;
        e.stopPropagation();
        if (value) onChange('');
        else e.currentTarget.blur();
      }}
    />
  );
}

/** LAUN-294: the display options, one panel of native controls. Saved on this device (decisions-T82 #1). */
export function DisplayOptions() {
  const [prefs, set] = useInboxPrefs();
  const [open, setOpen] = useState(false);
  const id = useId();
  const wrap = useRef<HTMLDivElement>(null);
  useEffect(() => {
    // Close on a press outside the button and the panel (decisions-T82 #13).
    if (!open) return;
    const onDown = (e: MouseEvent) => {
      if (!wrap.current?.contains(e.target as Node)) setOpen(false);
    };
    document.addEventListener('mousedown', onDown);
    return () => document.removeEventListener('mousedown', onDown);
  }, [open]);
  const toggleKind = (k: (typeof KINDS)[number]) =>
    set({
      priorityKinds: prefs.priorityKinds.includes(k)
        ? prefs.priorityKinds.filter((x) => x !== k)
        : KINDS.filter((x) => x === k || prefs.priorityKinds.includes(x)),
    });
  return (
    <div
      ref={wrap}
      className={styles.display}
      onKeyDown={(e) => {
        if (e.key === 'Escape' && open) {
          e.stopPropagation();
          setOpen(false);
        }
      }}
    >
      <button
        type="button"
        className={ui.btn}
        aria-expanded={open}
        aria-controls={id}
        onClick={() => setOpen(!open)}
      >
        Display
      </button>
      {open && (
        <div
          id={id}
          role="group"
          aria-label="Display options"
          className={styles.displayPanel}
          data-no-hotkeys
        >
          <label className={styles.opt}>
            <input
              type="checkbox"
              checked={prefs.unreadFirst}
              onChange={(e) => set({ unreadFirst: e.target.checked })}
            />
            Show unread first
          </label>
          <label className={styles.opt}>
            Group by
            <select value={prefs.groupBy} onChange={(e) => set({ groupBy: e.target.value as GroupBy })}>
              {(Object.keys(GROUP_LABEL) as GroupBy[]).map((g) => (
                <option key={g} value={g}>
                  {GROUP_LABEL[g]}
                </option>
              ))}
            </select>
          </label>
          <label className={styles.opt}>
            Badge
            <select value={prefs.badge} onChange={(e) => set({ badge: e.target.value as BadgeMode })}>
              {(Object.keys(BADGE_LABEL) as BadgeMode[]).map((b) => (
                <option key={b} value={b}>
                  {BADGE_LABEL[b]}
                </option>
              ))}
            </select>
          </label>
          <fieldset className={styles.kinds}>
            <legend>Priority tab shows</legend>
            {KINDS.map((k) => (
              <label key={k} className={styles.opt}>
                <input
                  type="checkbox"
                  checked={prefs.priorityKinds.includes(k)}
                  onChange={() => toggleKind(k)}
                />
                {KIND_LABEL[k]}
              </label>
            ))}
          </fieldset>
        </div>
      )}
    </div>
  );
}

export type { InboxPrefs };
