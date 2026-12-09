import { useEffect, useRef, useState } from 'react';
import { useLocation } from 'react-router-dom';
import { useMarkWhatsNewSeen, useMyPreferences } from '../api/queries';
import { registerModal } from '../lib/hotkeys';
import { Floating } from '../ui/Floating';
import { IconSparkle } from '../ui/Icons';
import ui from '../styles/ui.module.css';
import styles from './whatsnew.module.css';
import { entries as allEntries, unseenEntries, type WhatsNewEntry } from './entries';

const SHORT = 5;

function Popover({
  anchor,
  list,
  unseen,
  onClose,
}: {
  anchor: HTMLElement;
  list: WhatsNewEntry[];
  unseen: Set<string>;
  onClose: (restore: boolean) => void;
}) {
  const [all, setAll] = useState(false);
  useEffect(() => registerModal(), []);
  // Focus goes into the panel, so Esc and Tab reach it and a screen reader reads the dialog.
  const dialog = useRef<HTMLDivElement>(null);
  useEffect(() => dialog.current?.focus(), []);
  const shown = all ? list : list.slice(0, SHORT);
  return (
    <Floating anchor={anchor} onClose={onClose} label="What's new" width={380}>
      <div ref={dialog} className={styles.pop} role="dialog" aria-label="What's new" tabIndex={-1}>
        <div className={styles.head}>
          <strong>What's new</strong>
        </div>
        <div className={styles.body}>
          {shown.length === 0 && <p className={styles.empty}>Nothing to show yet.</p>}
          <ul className={styles.list}>
            {shown.map((e) => (
              <li key={e.id} className={styles.entry}>
                <div className={styles.title}>
                  <strong>{e.title}</strong>
                  {unseen.has(e.id) && <span className={styles.new}>New</span>}
                </div>
                <time className={styles.date} dateTime={e.date}>
                  {e.date}
                </time>
                {e.lines.map((l, i) => (
                  <p key={i} className={styles.line}>
                    {l}
                  </p>
                ))}
                {e.link && (
                  <a href={e.link} target="_blank" rel="noopener noreferrer" className={styles.more}>
                    Read more
                  </a>
                )}
              </li>
            ))}
          </ul>
        </div>
        {!all && list.length > SHORT && (
          <div className={styles.foot}>
            <button type="button" className={ui.btn} onClick={() => setAll(true)}>
              See older
            </button>
          </div>
        )}
      </div>
    </Floating>
  );
}

/**
 * The "What's new" button next to the inbox (LAUN-213, decisions-T52-whats-new.md): a dot while an entry is
 * unseen; opening the list marks the newest entry seen (server side, so it follows the person).
 * `list` is a prop for tests; the app uses the built-in entries.
 */
export function WhatsNewButton({ list = allEntries }: { list?: WhatsNewEntry[] }) {
  const [anchor, setAnchor] = useState<HTMLButtonElement | null>(null);
  const [open, setOpen] = useState(false);
  // The entries that were unseen when the list opened: the marks stay while the popover is open.
  const [snapshot, setSnapshot] = useState<Set<string>>(new Set());
  const loc = useLocation();
  const prefs = useMyPreferences();
  const mark = useMarkWhatsNewSeen();
  // Until the server answers nothing is known: no dot.
  const unseen = prefs.data ? unseenEntries(list, prefs.data.whatsNewSeen) : [];
  // Refused (an agent token): no button at all.
  const hidden = prefs.isError;
  const label = unseen.length > 0 ? `What's new, ${unseen.length} unseen` : "What's new";
  useEffect(() => setOpen(false), [loc.pathname]);
  const toggle = () => {
    if (open) return setOpen(false);
    setSnapshot(new Set(unseen.map((e) => e.id)));
    setOpen(true);
    if (unseen.length > 0) mark.mutate(list[0]!.id);
  };
  if (hidden) return null;
  return (
    <>
      <button
        type="button"
        ref={setAnchor}
        className={`${ui.btn} ${ui.ghost} ${ui.icon} ${styles.button}`}
        aria-label={label}
        aria-haspopup="dialog"
        aria-expanded={open}
        title="What's new"
        onClick={toggle}
      >
        <IconSparkle />
        {unseen.length > 0 && <span className={styles.dot} data-testid="whatsnew-dot" aria-hidden="true" />}
      </button>
      {open && anchor && (
        <Popover
          anchor={anchor}
          list={list}
          unseen={snapshot}
          onClose={(restore) => {
            setOpen(false);
            if (restore) anchor.focus();
          }}
        />
      )}
    </>
  );
}
