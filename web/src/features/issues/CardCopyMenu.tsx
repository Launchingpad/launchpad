import { useEffect, useRef, useState, type KeyboardEvent } from 'react';
import { useHref } from 'react-router-dom';
import { copyText } from '../../lib/copyText';
import { Floating } from '../../ui/Floating';
import { useToast } from '../../ui/Toast';
import styles from './issues.module.css';

// LAUN-326: a small "Copy" menu on a board card: the issue link and the issue id. The button sits above the
// card's title overlay (`.card button`); the board's drag and click rules already skip a button. The panel is
// a Floating portal on <body>, so the column's overflow (`.cards`) cannot clip it and the next card cannot cover it.
export function CardCopyMenu({ org, identifier }: { org: string; identifier: string }) {
  const toast = useToast();
  const href = useHref(`/${org}/issue/${identifier}`);
  const [anchor, setAnchor] = useState<HTMLButtonElement | null>(null);
  const [open, setOpen] = useState(false);
  const menu = useRef<HTMLDivElement>(null);

  useEffect(() => {
    if (open) menu.current?.querySelector<HTMLElement>('[role="menuitem"]')?.focus();
  }, [open]);

  function close(restoreFocus: boolean) {
    setOpen(false);
    if (restoreFocus) anchor?.focus();
  }
  async function copy(text: string, said: string) {
    close(true);
    if (await copyText(text)) toast.show(said);
    else toast.show('Could not copy', { kind: 'error' });
  }
  const onKey = (e: KeyboardEvent) => {
    if (e.key !== 'ArrowDown' && e.key !== 'ArrowUp') return;
    const nodes = [...(menu.current?.querySelectorAll<HTMLElement>('[role="menuitem"]') ?? [])];
    e.preventDefault();
    const i = nodes.indexOf(document.activeElement as HTMLElement);
    nodes[(i + (e.key === 'ArrowDown' ? 1 : -1) + nodes.length) % nodes.length]?.focus();
  };

  return (
    // A React event from the portalled panel bubbles to the card (its drag and click handlers). Stop it here,
    // above the Floating panel, so Floating's own mousedown handling still runs.
    <span
      className={styles.copyMenu}
      onClick={(e) => e.stopPropagation()}
      onPointerDown={(e) => e.stopPropagation()}
      onMouseDown={(e) => e.stopPropagation()}
    >
      <button
        ref={setAnchor}
        type="button"
        className={styles.copyBtn}
        aria-haspopup="menu"
        aria-expanded={open}
        aria-label={`Copy ${identifier}`}
        onClick={() => setOpen((o) => !o)}
      >
        Copy
      </button>
      {open && (
        <Floating anchor={anchor} onClose={close} label="Copy" width={160}>
          <div ref={menu} role="menu" aria-label={`Copy ${identifier}`} onKeyDown={onKey}>
            <button
              type="button"
              role="menuitem"
              className={styles.copyItem}
              onClick={() => void copy(new URL(href, window.location.origin).toString(), 'Link copied')}
            >
              Copy link
            </button>
            <button
              type="button"
              role="menuitem"
              className={styles.copyItem}
              onClick={() => void copy(identifier, 'ID copied')}
            >
              Copy ID
            </button>
          </div>
        </Floating>
      )}
    </span>
  );
}
