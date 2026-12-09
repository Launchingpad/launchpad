import { useEffect, useRef, useState } from 'react';
import { Link, useNavigate, useParams } from 'react-router-dom';
import { useQueryClient } from '@tanstack/react-query';
import { keys } from '../../api/keys';
import { useOrgSlug } from '../../api/org';
import { ApiError } from '../../api/errors';
import type { Dashboard, DashboardWidget } from '../../api/types';
import { usePageTitle } from '../../lib/documentTitle';
import { Dialog } from '../../ui/Dialog';
import { ErrorState, SkeletonRows } from '../../ui/States';
import ui from '../../styles/ui.module.css';
import { BarChart } from '../insights/BarChart';
import { Table } from '../insights/InsightsPage';
import { ScatterChart } from '../insights/ScatterChart';
import {
  formatValue,
  isTimeMeasure,
  listLink,
  parseState,
  queryFullyRead,
  type Dim,
} from '../insights/insightsModel';
import {
  dashboardError,
  useDashboard,
  useDeleteDashboard,
  useDeleteWidget,
  useUpdateDashboard,
  useUpdateWidget,
  useWidgetRun,
} from './queries';
import { SCOPE_LABEL } from './DashboardsPage';
import styles from './dashboards.module.css';

/** One widget: it runs `resolvedQuery` against GET /insights as the viewer and draws a chart, a metric or a table. */
function WidgetCard({
  dashboard,
  w,
  index,
  last,
  busy,
  onMove,
  onRemove,
}: {
  dashboard: Dashboard;
  w: DashboardWidget;
  index: number;
  last: boolean;
  busy: boolean;
  onMove: (w: DashboardWidget, to: number, dir: 'up' | 'down') => void;
  onRemove: (w: DashboardWidget, index: number) => void;
}) {
  const org = useOrgSlug();
  const nav = useNavigate();
  const run = useWidgetRun(w.resolvedQuery, !w.resolveError);
  const d = run.data;
  // The issue list for a group, with the filters it can express. The API's own slice and segment are used:
  // a widget query without a slice means one total here.
  const state = d
    ? { ...parseState(new URLSearchParams(w.resolvedQuery)), slice: d.slice as Dim | 'none' }
    : null;
  const time = d ? isTimeMeasure(d.measure) : false;
  // A filter the page state does not hold would be missing from the link (LAUN-426): no link then.
  const readable = queryFullyRead(new URLSearchParams(w.resolvedQuery));
  const metricLink =
    readable && state && d && d.measure === 'count'
      ? listLink(org, { ...state, slice: 'none' }, 'none', null)
      : null;

  return (
    <article className={styles.card} aria-label={w.title} data-card={w.id} tabIndex={-1}>
      <div className={styles.cardHead}>
        <h2>{w.title}</h2>
        {dashboard.canEdit && (
          <>
            <button
              type="button"
              className={ui.btn}
              aria-label={`Move ${w.title} earlier`}
              data-move={`${w.id}-up`}
              disabled={index === 0 || busy}
              onClick={() => onMove(w, index - 1, 'up')}
            >
              ↑
            </button>
            <button
              type="button"
              className={ui.btn}
              aria-label={`Move ${w.title} later`}
              data-move={`${w.id}-down`}
              disabled={last || busy}
              onClick={() => onMove(w, index + 1, 'down')}
            >
              ↓
            </button>
            <button
              type="button"
              className={ui.btn}
              aria-label={`Remove ${w.title}`}
              disabled={busy}
              onClick={() => onRemove(w, index)}
            >
              Remove
            </button>
          </>
        )}
      </div>
      {w.resolveError && (
        <p className={styles.error} role="alert">
          Could not apply the dashboard filters to this widget. Change the dashboard filters or the widget.
        </p>
      )}
      {!w.resolveError && run.isPending && <SkeletonRows n={3} />}
      {!w.resolveError && run.isError && <ErrorState error={run.error} onRetry={() => void run.refetch()} />}
      {d && state && w.kind === 'metric' && (
        <div>
          {metricLink ? (
            <Link
              to={metricLink}
              className={styles.metric}
              aria-label={`${d.total.count} issues. Open the issues`}
            >
              {d.total.count}
            </Link>
          ) : (
            <div className={styles.metric}>
              {time
                ? formatValue(d.measure, d.total.p50)
                : d.measure === 'estimate'
                  ? d.total.sum
                  : d.total.count}
            </div>
          )}
          <div className={styles.metricLabel}>
            {time ? 'median, ' : ''}
            {d.total.count} {d.total.count === 1 ? 'issue' : 'issues'}
          </div>
        </div>
      )}
      {d && state && w.kind === 'table' && <Table data={d} />}
      {d && state && w.kind === 'chart' && (
        <>
          {time && d.points.length > 0 && (
            <ScatterChart data={d} issueHref={(ident) => `/${org}/issue/${ident}`} onOpen={(u) => nav(u)} />
          )}
          {(!time || d.slice !== 'none') &&
            (d.slices.length ? (
              <BarChart
                data={d}
                href={(ref) =>
                  !readable ||
                  d.measure !== 'count' ||
                  d.slice === 'none' ||
                  d.slice === 'created' ||
                  d.slice === 'completed'
                    ? null
                    : listLink(org, state, state.slice, ref)
                }
                onOpen={(u) => nav(u)}
              />
            ) : (
              <p className={styles.empty}>No issues match.</p>
            ))}
          {!time && d.slice === 'none' && (
            <p className={styles.empty}>This chart has no slice; the total is {d.total.count}.</p>
          )}
          {time && d.points.length === 0 && (
            <p className={styles.empty}>No issues have a value for this measure.</p>
          )}
        </>
      )}
    </article>
  );
}

const FILTER_KEYS = ['priority', 'createdFrom', 'createdTo'] as const;

/** The dashboard filters: a small set applied to every widget (the API takes any issue filter). */
function Filters({ d }: { d: Dashboard }) {
  const upd = useUpdateDashboard(d.id);
  const sp = new URLSearchParams(d.filters);
  const [vals, setVals] = useState<Record<string, string>>(
    Object.fromEntries(FILTER_KEYS.map((k) => [k, sp.get(k) ?? ''])),
  );
  const apply = () => {
    // Keep every other stored filter; replace the three this form shows.
    const next = new URLSearchParams(d.filters);
    for (const k of FILTER_KEYS) {
      if (vals[k]) next.set(k, vals[k]);
      else next.delete(k);
    }
    upd.mutate({ filters: next.toString() });
  };
  return (
    <form
      className={styles.form}
      aria-label="Dashboard filters"
      onSubmit={(e) => {
        e.preventDefault();
        apply();
      }}
    >
      <label className={styles.field}>
        <span>Priority</span>
        <select value={vals.priority} onChange={(e) => setVals({ ...vals, priority: e.target.value })}>
          <option value="">Any priority</option>
          {[1, 2, 3, 4, 0].map((p) => (
            <option key={p} value={p}>
              {['No priority', 'Urgent', 'High', 'Medium', 'Low'][p]}
            </option>
          ))}
        </select>
      </label>
      <label className={styles.field}>
        <span>Created from (UTC)</span>
        <input
          type="date"
          value={vals.createdFrom}
          onChange={(e) => setVals({ ...vals, createdFrom: e.target.value })}
        />
      </label>
      <label className={styles.field}>
        <span>Created before (UTC)</span>
        <input
          type="date"
          value={vals.createdTo}
          onChange={(e) => setVals({ ...vals, createdTo: e.target.value })}
        />
      </label>
      <button type="submit" className={ui.btn} disabled={upd.isPending}>
        Apply filters
      </button>
      <p className={styles.note}>
        Filters apply to every widget and replace the same filter inside a widget.
        {d.scope === 'team' && ' A team dashboard always shows its own team.'}
      </p>
      {upd.isError && (
        <p className={styles.error} role="alert">
          {dashboardError(upd.error)}
        </p>
      )}
    </form>
  );
}

/** The confirm of a dashboard delete, in the app's dialog. */
function DeleteDialog({ d, onClose }: { d: Dashboard; onClose: () => void }) {
  const org = useOrgSlug();
  const nav = useNavigate();
  const del = useDeleteDashboard(d.id);
  const [error, setError] = useState<string | null>(null);
  return (
    <Dialog title="Delete dashboard" onClose={onClose} width={420}>
      <p>
        Delete the dashboard &ldquo;{d.name}&rdquo; and its {d.widgetCount}{' '}
        {d.widgetCount === 1 ? 'widget' : 'widgets'}?
        {d.scope !== 'personal' ? ' Everyone who can see it loses it.' : ''} No issue is deleted.
      </p>
      {error && (
        <p role="alert" className={`${ui.banner} ${ui.errorBanner}`}>
          {error}
        </p>
      )}
      <div className={styles.dialogFoot}>
        <button type="button" className={`${ui.btn} ${ui.ghost}`} onClick={onClose} data-autofocus>
          Cancel
        </button>
        <button
          type="button"
          className={`${ui.btn} ${ui.danger}`}
          disabled={del.isPending}
          onClick={() =>
            del.mutate(undefined, {
              onSuccess: () => nav(`/${org}/dashboards`),
              onError: (e) =>
                setError(
                  e instanceof ApiError && e.status === 403
                    ? 'You cannot delete this dashboard.'
                    : 'Could not delete the dashboard. Try again.',
                ),
            })
          }
        >
          {del.isPending ? 'Deleting…' : 'Delete dashboard'}
        </button>
      </div>
    </Dialog>
  );
}

/** The filters that apply, read only: every viewer sees what the numbers are filtered by. */
function AppliedFilters({ d }: { d: Dashboard }) {
  const pairs = [...new URLSearchParams(d.filters)];
  if (!pairs.length && !d.team) return null;
  return (
    <p className={styles.note}>
      Filters: {d.team ? `team ${d.team}` : ''}
      {d.team && pairs.length ? ', ' : ''}
      {pairs.map(([k, v]) => `${k} ${v}`).join(', ')}.
    </p>
  );
}

/** One dashboard (LAUN-305): the widgets run as the viewer; Refresh runs them again. */
export function DashboardPage() {
  const { dashboard = '' } = useParams();
  const org = useOrgSlug();
  const qc = useQueryClient();
  const q = useDashboard(dashboard);
  const upd = useUpdateWidget(dashboard);
  const del = useDeleteWidget(dashboard);
  usePageTitle(q.data?.name ?? 'Dashboard');
  const [showFilters, setShowFilters] = useState(false);
  const [deleting, setDeleting] = useState(false);
  const [announce, setAnnounce] = useState('');
  // After a move or a remove the cards are redrawn: focus goes to the moved button or the card that took the place.
  const focus = useRef<
    { kind: 'move'; id: string; dir: 'up' | 'down' } | { kind: 'card'; id: string } | null
  >(null);
  const widgets = q.data?.widgets;
  useEffect(() => {
    const f = focus.current;
    if (!f) return;
    focus.current = null;
    if (f.kind === 'move') {
      const own = document.querySelector<HTMLElement>(`[data-move="${f.id}-${f.dir}"]`);
      const other = document.querySelector<HTMLElement>(
        `[data-move="${f.id}-${f.dir === 'up' ? 'down' : 'up'}"]`,
      );
      (own && !own.hasAttribute('disabled') ? own : other)?.focus();
    } else document.querySelector<HTMLElement>(`[data-card="${f.id}"]`)?.focus();
  }, [widgets]);

  if (q.isPending) return <SkeletonRows />;
  if (q.isError) return <ErrorState error={q.error} onRetry={() => void q.refetch()} />;
  const d = q.data;
  const list = d.widgets ?? [];
  const busy = upd.isPending || del.isPending;

  const refresh = async () => {
    // The widget runs are under the insights key; a fresh dashboard read also refreshes the resolved queries.
    await qc.invalidateQueries({ queryKey: [...keys.dashboards(org), dashboard], exact: true });
    await qc.invalidateQueries({ queryKey: ['org', org, 'insights'] });
  };
  const move = (w: DashboardWidget, to: number, dir: 'up' | 'down') => {
    focus.current = { kind: 'move', id: w.id, dir };
    upd.mutate(
      { widget: w.id, body: { position: to } },
      {
        onSuccess: () => setAnnounce(`Moved ${w.title} to position ${to + 1} of ${list.length}.`),
        onError: () => {
          focus.current = null;
          setAnnounce(`Could not move ${w.title}.`);
        },
      },
    );
  };
  const remove = (w: DashboardWidget, index: number) => {
    const next = list[index + 1] ?? list[index - 1];
    focus.current = next ? { kind: 'card', id: next.id } : null;
    del.mutate(w.id, {
      onSuccess: () => setAnnounce(`Removed ${w.title}.`),
      onError: () => {
        focus.current = null;
        setAnnounce(`Could not remove ${w.title}.`);
      },
    });
  };

  return (
    <div className={styles.page}>
      <div className={styles.head}>
        <Link to={`/${org}/dashboards`}>Dashboards</Link>
        <h1>{d.name}</h1>
        <span className={styles.tag}>{SCOPE_LABEL[d.scope]}</span>
        {d.team && <span className={styles.tag}>{d.team}</span>}
        <span className={styles.grow} />
        <button type="button" className={ui.btn} onClick={() => void refresh()}>
          Refresh
        </button>
        {d.canEdit && (
          <button
            type="button"
            className={ui.btn}
            aria-pressed={showFilters}
            onClick={() => setShowFilters(!showFilters)}
          >
            Filters
          </button>
        )}
        <Link to={`/${org}/insights`} className={ui.btn}>
          Add an insight
        </Link>
        {d.canEdit && (
          <button type="button" className={ui.btn} onClick={() => setDeleting(true)}>
            Delete
          </button>
        )}
      </div>
      {d.description && <p className={styles.note}>{d.description}</p>}
      <AppliedFilters d={d} />
      {showFilters && d.canEdit && <Filters key={d.updatedAt} d={d} />}
      {list.length === 0 ? (
        <p className={styles.empty}>
          This dashboard has no widgets. Open <Link to={`/${org}/insights`}>Insights</Link> and choose{' '}
          <strong>Add to dashboard</strong>.
        </p>
      ) : (
        <div className={styles.grid}>
          {list.map((w, i) => (
            <WidgetCard
              key={w.id}
              dashboard={d}
              w={w}
              index={i}
              last={i === list.length - 1}
              busy={busy}
              onMove={move}
              onRemove={remove}
            />
          ))}
        </div>
      )}
      <p className="sr-only" role="status" aria-live="polite">
        {announce}
      </p>
      <p className={styles.note}>
        Numbers cover only the issues you can see, so another person may see other numbers on the same
        dashboard.
      </p>
      {deleting && <DeleteDialog d={d} onClose={() => setDeleting(false)} />}
    </div>
  );
}
