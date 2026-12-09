import { useEffect, useRef } from 'react';
import { PriorityIcon } from '../../ui/Icons';
import { PRIORITIES } from '../../lib/priority';
import ui from '../../styles/ui.module.css';
import styles from './projects.module.css';

/**
 * A small floating menu of the five priorities (LAUN-275), opened from the row context menu or the `p` key.
 * It is placed at a point of the screen; Escape and a click outside close it; the arrow keys move.
 */
export function ProjectPriorityMenu({
  x,
  y,
  title,
  current,
  onPick,
  onClose,
  returnTo,
  ignore,
}: {
  x: number;
  y: number;
  /** Names what the choice changes, for example "Set priority for 3 projects". */
  title: string;
  /** The priority all chosen projects share, when they do. */
  current?: number;
  onPick: (priority: number) => void;
  onClose: () => void;
  /** Gets focus back after Escape or a pick; default is the element focused when the menu opened. */
  returnTo?: React.RefObject<HTMLElement | null>;
  /** A click inside this element does not count as outside (the button that toggles the menu). */
  ignore?: React.RefObject<HTMLElement | null>;
}) {
  const ref = useRef<HTMLDivElement>(null);
  // The element that had focus when the menu opened; Escape and a pick give focus back to it.
  const opener = useRef<HTMLElement | null>(document.activeElement as HTMLElement | null);
  const closeRef = useRef(onClose);
  closeRef.current = onClose;
  const restore = () => {
    const el = returnTo?.current ?? opener.current;
    if (el && el.isConnected) el.focus();
  };
  useEffect(() => {
    ref.current?.querySelector<HTMLElement>('[role="menuitem"]')?.focus();
    const onDown = (e: MouseEvent) => {
      const t = e.target as Node;
      if (ref.current?.contains(t) || ignore?.current?.contains(t)) return;
      closeRef.current();
    };
    // Escape works even when focus has left the menu (a click on the page body, say).
    const onEsc = (e: KeyboardEvent) => {
      if (e.key !== 'Escape') return;
      e.stopPropagation();
      closeRef.current();
      restore();
    };
    document.addEventListener('mousedown', onDown);
    document.addEventListener('keydown', onEsc);
    return () => {
      document.removeEventListener('mousedown', onDown);
      document.removeEventListener('keydown', onEsc);
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const onKey = (e: React.KeyboardEvent) => {
    if (e.key !== 'ArrowDown' && e.key !== 'ArrowUp') return;
    const nodes = [...(ref.current?.querySelectorAll<HTMLElement>('[role="menuitem"]') ?? [])];
    e.preventDefault();
    const i = nodes.indexOf(document.activeElement as HTMLElement);
    nodes[(i + (e.key === 'ArrowDown' ? 1 : -1) + nodes.length) % nodes.length]?.focus();
  };

  return (
    <div
      ref={ref}
      role="menu"
      aria-label={title}
      className={`${ui.panel} ${styles.ctxMenu}`}
      style={{
        left: Math.max(4, Math.min(x, window.innerWidth - 230)),
        top: Math.max(4, Math.min(y, window.innerHeight - 220)),
      }}
      onKeyDown={onKey}
    >
      <div className={ui.hint} style={{ padding: '6px 8px' }} role="presentation">
        {title}
      </div>
      {PRIORITIES.map((p) => (
        <button
          key={p.value}
          type="button"
          role="menuitem"
          className={`${ui.option} ${ui.menuRow}`}
          aria-current={current === p.value ? 'true' : undefined}
          onClick={() => {
            onPick(p.value);
            restore();
          }}
        >
          <PriorityIcon priority={p.value} />
          <span className={ui.menuText}>{p.label}</span>
          {current === p.value && <span className={`${ui.hint} ${ui.menuKey}`}>current</span>}
        </button>
      ))}
    </div>
  );
}
