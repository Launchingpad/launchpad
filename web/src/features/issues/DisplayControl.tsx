import { useEffect, useId, useRef, useState } from 'react';
import { IconChevron } from '../../ui/Icons';
import ui from '../../styles/ui.module.css';
import styles from './issues.module.css';
import {
  COMPLETED_DAYS,
  defaultDisplay,
  EXTRA_GROUPS,
  EXTRA_GROUP_NAMES,
  isDefaultDisplay,
  LANES,
  LANE_NAMES,
  ORDERS,
  ORDER_NAMES,
  PROPS,
  PROP_NAMES,
  type DisplayOptions,
  type DisplayProp,
} from './displayOptions';

/**
 * LAUN-289: the "Display" button and its panel (decisions-T85-display-options.md #5). Native controls, so Tab,
 * Space and a screen reader work without extra code. Escape closes and puts focus back on the button.
 */
export function DisplayControl({
  value,
  onChange,
  board,
  manual,
}: {
  value: DisplayOptions;
  onChange: (d: DisplayOptions) => void;
  /** The layout on screen: it decides which property list is shown. */
  board: boolean;
  /** The Sort control is Manual: Reverse has no meaning then (unless a new order is chosen). */
  manual: boolean;
}) {
  const [open, setOpen] = useState(false);
  const wrap = useRef<HTMLDivElement>(null);
  const trigger = useRef<HTMLButtonElement>(null);
  const panelId = useId();
  useEffect(() => {
    if (!open) return;
    const onDown = (e: MouseEvent) => {
      if (!wrap.current?.contains(e.target as Node)) setOpen(false);
    };
    document.addEventListener('mousedown', onDown);
    return () => document.removeEventListener('mousedown', onDown);
  }, [open]);

  const set = (p: Partial<DisplayOptions>) => onChange({ ...value, ...p });
  const props = board ? value.cardProps : value.rowProps;
  const toggleProp = (p: DisplayProp) => {
    const next = props.includes(p) ? props.filter((x) => x !== p) : [...props, p];
    const ordered = PROPS.filter((x) => next.includes(x));
    set(board ? { cardProps: ordered } : { rowProps: ordered });
  };
  const reverseOff = manual && value.order === 'default';
  const custom = !isDefaultDisplay(value);

  return (
    <div
      className={`${ui.popWrap} ${styles.columnsWrap}`}
      ref={wrap}
      onKeyDown={(e) => {
        if (e.key === 'Escape' && open) {
          e.stopPropagation();
          setOpen(false);
          trigger.current?.focus();
        }
      }}
    >
      <button
        ref={trigger}
        type="button"
        className={ui.btn}
        aria-expanded={open}
        aria-controls={open ? panelId : undefined}
        onClick={() => setOpen((o) => !o)}
      >
        Display{custom ? ' (changed)' : ''}
        <IconChevron />
      </button>
      {open && (
        <div
          id={panelId}
          role="group"
          data-no-hotkeys=""
          aria-label="Display options"
          className={`${ui.panel} ${ui.panelRight} ${styles.columnsPanel}`}
        >
          <label className={styles.displayField}>
            <span>Group by</span>
            <select
              value={value.group}
              onChange={(e) => set({ group: e.target.value as DisplayOptions['group'] })}
            >
              {EXTRA_GROUPS.map((g) => (
                <option key={g} value={g}>
                  {EXTRA_GROUP_NAMES[g]}
                </option>
              ))}
            </select>
          </label>
          {board && (
            <label className={styles.displayField}>
              <span>Swimlanes</span>
              <select
                value={value.lanes}
                onChange={(e) => set({ lanes: e.target.value as DisplayOptions['lanes'] })}
              >
                {LANES.map((l) => (
                  <option key={l} value={l}>
                    {LANE_NAMES[l]}
                  </option>
                ))}
              </select>
            </label>
          )}
          <label className={styles.displayField}>
            <span>Order by</span>
            <select
              value={value.order}
              onChange={(e) => set({ order: e.target.value as DisplayOptions['order'] })}
            >
              {ORDERS.map((o) => (
                <option key={o} value={o}>
                  {ORDER_NAMES[o]}
                </option>
              ))}
            </select>
          </label>
          <label className={styles.columnsRow}>
            <input
              type="checkbox"
              checked={value.reverse && !reverseOff}
              disabled={reverseOff}
              onChange={(e) => set({ reverse: e.target.checked })}
            />
            <span>Reverse order{reverseOff ? ' (not for Manual)' : ''}</span>
          </label>
          <div className={styles.columnsHead} aria-hidden="true">
            Show
          </div>
          <label className={styles.columnsRow}>
            <input
              type="checkbox"
              checked={!value.hideSubIssues}
              onChange={(e) => set({ hideSubIssues: !e.target.checked })}
            />
            <span>Sub-issues</span>
          </label>
          <label className={styles.displayField}>
            <span>Completed issues</span>
            <select
              value={value.completedDays}
              onChange={(e) => set({ completedDays: Number(e.target.value) })}
            >
              {COMPLETED_DAYS.map((d) => (
                <option key={d} value={d}>
                  {d === 0 ? 'All' : `Last ${d} days`}
                </option>
              ))}
            </select>
          </label>
          <div className={styles.columnsHead} aria-hidden="true">
            Properties on {board ? 'cards' : 'rows'}
          </div>
          {PROPS.map((p) => (
            <label key={p} className={styles.columnsRow}>
              <input type="checkbox" checked={props.includes(p)} onChange={() => toggleProp(p)} />
              <span>{PROP_NAMES[p]}</span>
            </label>
          ))}
          <p className={ui.hint}>
            Kept for this page. When you are signed in, they follow you to every device. A personal saved view
            holds them too.
          </p>
          <button
            type="button"
            className={`${ui.btn} ${ui.ghost}`}
            disabled={!custom}
            onClick={() => onChange(defaultDisplay)}
          >
            Reset display options
          </button>
        </div>
      )}
    </div>
  );
}
