import type { ReactNode } from 'react';
import type { Group } from '../../lib/group';
import { IconChevron } from '../../ui/Icons';
import { Points } from './Points';
import styles from './issues.module.css';

/** A lane's folded state is kept per kind, so a shared key (the "none" lane) does not stay folded across kinds. */
export const laneId = (kind: string, key: string) => `${kind}:${key}`;

/** The board's columns holding only one lane's cards. */
export const laneColumns = (lane: Group, columns: Group[]): Group[] => {
  const ids = new Set(lane.issues.map((i) => i.id));
  return columns.map((c) => ({ ...c, issues: c.issues.filter((i) => ids.has(i.id)) }));
};

/**
 * The selection after a drop of `moved` cards. Without lanes a drop spends the whole selection; with lanes only the
 * cards that moved leave it, so a selection made in another lane stays.
 */
export const spendSelection = (
  selected: ReadonlySet<string>,
  moved: readonly { id: string }[],
  lanes: boolean,
) => (lanes ? new Set([...selected].filter((id) => !moved.some((m) => m.id === id))) : new Set<string>());

/**
 * LAUN-401 (decisions-T141): board swimlanes. One collapsible lane per value of the chosen grouping; each lane is
 * the same row of columns as the plain board, holding only the lane's cards, so the columns line up. A lane with no
 * cards is not drawn. The collapsed lanes live in memory only (they are a view of the page, not a choice to keep).
 */
export function Swimlanes({
  lanes,
  columns,
  label,
  kind,
  closed,
  onToggle,
  render,
}: {
  lanes: Group[];
  columns: Group[];
  /** What the lanes are, for the region name ("Cycle", "Assignee"). */
  label: string;
  /** The lane kind, part of each lane's folded id. */
  kind: string;
  /** The folded lanes (`laneId`), kept by the page so the keyboard walk can skip them. */
  closed: ReadonlySet<string>;
  onToggle: (id: string) => void;
  /** One lane's board: the columns with the lane's cards only. */
  render: (columns: Group[], lane: Group) => ReactNode;
}) {
  return (
    <div className={styles.lanes} role="group" aria-label={`${label} swimlanes`} data-testid="swimlanes">
      {lanes.map((lane) => {
        const cols = laneColumns(lane, columns);
        const open = !closed.has(laneId(kind, lane.key));
        return (
          <section
            key={lane.key}
            className={styles.lane}
            aria-label={`${lane.name}, ${lane.issues.length} ${lane.issues.length === 1 ? 'issue' : 'issues'}`}
          >
            <h2 className={styles.laneHead}>
              <button
                type="button"
                className={styles.laneToggle}
                aria-expanded={open}
                onClick={(e) => {
                  e.currentTarget.focus(); // Safari does not focus a button on click
                  onToggle(laneId(kind, lane.key));
                }}
              >
                <span className={open ? styles.laneChevOpen : styles.laneChev} aria-hidden="true">
                  <IconChevron />
                </span>
                {lane.name} <span className={styles.count}>{lane.issues.length}</span>
                <Points issues={lane.issues} />
              </button>
            </h2>
            {open && render(cols, lane)}
          </section>
        );
      })}
    </div>
  );
}
