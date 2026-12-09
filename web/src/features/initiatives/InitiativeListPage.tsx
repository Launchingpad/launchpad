import { useMemo, useState, type CSSProperties } from 'react';
import { Link, useNavigate } from 'react-router-dom';
import { INITIATIVE_STATUS_LABEL, useInitiatives } from '../../api/initiatives';
import { useOrgSlug } from '../../api/org';
import { usePageTitle } from '../../lib/documentTitle';
import ui from '../../styles/ui.module.css';
import { LabelPill } from '../../ui/LabelPill';
import { EmptyState, ErrorState, SkeletonRows } from '../../ui/States';
import { formatDay, todayString } from '../projects/projects';
import { useIsOrgAdmin } from '../settings/access';
import { InitiativeFormDialog } from './InitiativeFormDialog';
import { InitiativeHealth } from './InitiativeHealth';
import { InitiativeProgress } from './InitiativeProgress';
import {
  groupInitiatives,
  nestInitiatives,
  overdue,
  readCollapsed,
  writeCollapsed,
  type GroupBy,
} from './initiativeText';
import styles from './initiatives.module.css';

const GROUPS: { value: GroupBy; label: string }[] = [
  { value: 'status', label: 'Status' },
  { value: 'owner', label: 'Owner' },
  { value: 'targetDate', label: 'Target date' },
];

/**
 * The Initiatives page (LAUN-271): the initiatives the caller sees, grouped by status, owner or target quarter.
 * A sub-initiative stands under its parent inside a group (LAUN-273); the fold of each parent is kept on this device.
 */
export function InitiativeListPage() {
  usePageTitle('Initiatives');
  const org = useOrgSlug();
  const nav = useNavigate();
  const isAdmin = useIsOrgAdmin();
  const [by, setBy] = useState<GroupBy>('status');
  const [archived, setArchived] = useState(false);
  const [creating, setCreating] = useState(false);
  const [collapsed, setCollapsed] = useState(() => readCollapsed(org));
  const q = useInitiatives(archived);
  const names = useMemo(() => new Map((q.data ?? []).map((i) => [i.id, i.name])), [q.data]);
  function fold(id: string) {
    const next = new Set(collapsed);
    if (!next.delete(id)) next.add(id);
    setCollapsed(next);
    writeCollapsed(org, next);
  }
  const groups = useMemo(() => groupInitiatives(q.data ?? [], by), [q.data, by]);
  const today = todayString();

  return (
    <div className={styles.page}>
      <div className={styles.head}>
        <h1 className={styles.h1}>Initiatives</h1>
        <div className={styles.tools}>
          <label className={styles.check}>
            Group by
            <select
              className={ui.select}
              aria-label="Group by"
              value={by}
              onChange={(e) => setBy(e.target.value as GroupBy)}
            >
              {GROUPS.map((g) => (
                <option key={g.value} value={g.value}>
                  {g.label}
                </option>
              ))}
            </select>
          </label>
          <label className={styles.check}>
            <input type="checkbox" checked={archived} onChange={(e) => setArchived(e.target.checked)} />
            Show archived
          </label>
          {isAdmin && (
            <button type="button" className={`${ui.btn} ${ui.primary}`} onClick={() => setCreating(true)}>
              New initiative
            </button>
          )}
        </div>
      </div>
      <div className={styles.scroll}>
        {q.isPending ? (
          <SkeletonRows />
        ) : q.isError ? (
          <ErrorState
            error={q.error}
            onRetry={() => void q.refetch()}
            title="Could not load the initiatives"
          />
        ) : q.data.length === 0 ? (
          <EmptyState title="No initiatives yet">
            <p>
              An initiative groups projects under a goal.
              {isAdmin ? ' Create the first one.' : ' An admin can create them.'}
            </p>
          </EmptyState>
        ) : (
          groups.map((g) => (
            <section key={g.key} className={styles.group} aria-label={g.title}>
              <h2 className={styles.groupHead}>
                {g.title} <span className={styles.count}>{g.items.length}</span>
              </h2>
              <ul className={styles.list}>
                {(() => {
                  const rows = nestInitiatives(g.items, collapsed);
                  const tree = rows.some((r) => r.children > 0 || r.depth > 0);
                  return rows.map(({ initiative: i, depth, children }) => (
                    <li
                      key={i.id}
                      className={tree ? styles.treeRow : undefined}
                      style={tree ? ({ '--depth': depth } as CSSProperties) : undefined}
                    >
                      {tree &&
                        (children > 0 ? (
                          <button
                            type="button"
                            className={styles.fold}
                            aria-expanded={!collapsed.has(i.id)}
                            aria-label={`${collapsed.has(i.id) ? 'Expand' : 'Collapse'} ${i.name}`}
                            onClick={() => fold(i.id)}
                          >
                            {collapsed.has(i.id) ? '▸' : '▾'}
                          </button>
                        ) : (
                          <span className={styles.foldSpace} aria-hidden="true" />
                        ))}
                      <Link to={`/${org}/initiatives/${i.id}`} className={styles.row}>
                        <span className={styles.title}>
                          {i.emoji && <span className={styles.emoji}>{i.emoji}</span>}
                          <span className={styles.name}>{i.name}</span>
                          {i.archivedAt && <span className={styles.muted}>(archived)</span>}
                          {i.parentId && depth === 0 && (
                            <span className={styles.muted}>
                              (in {names.get(i.parentId) ?? 'another initiative'})
                            </span>
                          )}
                          {i.labels.length > 0 && (
                            <span className={styles.labels}>
                              {i.labels.map((l) => (
                                <LabelPill key={l.id} label={l} />
                              ))}
                            </span>
                          )}
                        </span>
                        <span className={styles.status}>{INITIATIVE_STATUS_LABEL[i.status]}</span>
                        <InitiativeHealth health={i.health} />
                        <span className={styles.muted}>{i.owner?.name ?? 'No owner'}</span>
                        <span className={`${styles.muted} ${overdue(i, today) ? styles.overdue : ''}`}>
                          {i.targetDate ? formatDay(i.targetDate) : ''}
                        </span>
                        <InitiativeProgress initiative={i} />
                      </Link>
                    </li>
                  ));
                })()}
              </ul>
            </section>
          ))
        )}
      </div>
      {creating && (
        <InitiativeFormDialog
          onClose={() => setCreating(false)}
          onSaved={(i) => nav(`/${org}/initiatives/${i.id}`)}
        />
      )}
    </div>
  );
}
