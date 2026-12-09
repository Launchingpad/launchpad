import { useEffect, useId, useMemo, useState } from 'react';
import { Link, useNavigate, useSearchParams } from 'react-router-dom';
import { useOrgSlug } from '../../api/org';
import { useLabels, useTeams } from '../../api/queries';
import { usePageTitle } from '../../lib/documentTitle';
import { priorityLabel } from '../../lib/priority';
import { ErrorState, SkeletonRows } from '../../ui/States';
import { useAllProjects } from '../projects/queries';
import ui from '../../styles/ui.module.css';
import { BarChart } from './BarChart';
import { BurnUpChart, BurnUpTable } from './BurnUpChart';
import { ScatterChart } from './ScatterChart';
import {
  DIMS,
  MEASURES,
  burnupSeries,
  STATE_TYPES,
  defaultState,
  formatValue,
  isTimeDim,
  isTimeMeasure,
  listLink,
  parseState,
  tableRows,
  toApiQuery,
  toCsv,
  writeState,
  type Bucket,
  type Dim,
  type Insights,
  type InsightsState,
} from './insightsModel';
import { useBurnup, useInsights } from './queries';
import { dashboardError, useAddWidget, useDashboards } from '../dashboards/queries';
import styles from './insights.module.css';

function download(name: string, text: string): void {
  const url = URL.createObjectURL(new Blob([text], { type: 'text/csv;charset=utf-8' }));
  const a = document.createElement('a');
  a.href = url;
  a.download = name;
  document.body.appendChild(a);
  a.click();
  a.remove();
  URL.revokeObjectURL(url);
}

const CAPPED: Record<string, string> = {
  rows: 'Only the newest 100,000 issues were read.',
  slices: 'Only the first 200 groups are shown.',
  segments: 'Only the 20 largest segments are shown.',
  points: 'Only the newest 1,000 points are shown.',
  groups: 'Some groups were cut.',
};

/** The numbers of the chart as a real table: the accessible form, and what the CSV holds. */
export function Table({ data }: { data: Insights }) {
  const time = isTimeMeasure(data.measure);
  const f = (v: number | null) => formatValue(data.measure, v);
  const rows = tableRows(data);
  return (
    <table className={styles.table}>
      <caption className={styles.caption}>
        {MEASURES.find((m) => m.id === data.measure)?.label}, by{' '}
        {DIMS.find((d) => d.id === data.slice)?.label.toLowerCase() ?? 'nothing (one total)'}
        {data.segment !== 'none' &&
          `, segmented by ${DIMS.find((d) => d.id === data.segment)?.label.toLowerCase()}`}
        . Times are shown as days, hours and minutes; the CSV holds seconds.
      </caption>
      <thead>
        <tr>
          <th scope="col">Group</th>
          {data.segment !== 'none' && <th scope="col">Segment</th>}
          <th scope="col">Issues</th>
          {!time && data.measure !== 'count' && <th scope="col">Sum</th>}
          {data.measure !== 'count' && <th scope="col">Average</th>}
          {data.measure !== 'count' && (
            <>
              <th scope="col">Min</th>
              <th scope="col">p25</th>
              <th scope="col">p50</th>
              <th scope="col">p75</th>
              <th scope="col">p90</th>
              <th scope="col">p95</th>
              <th scope="col">Max</th>
            </>
          )}
        </tr>
      </thead>
      <tbody>
        {[{ key: '', label: 'Total', segment: null, stats: data.total }, ...rows].map((r, i) => (
          <tr key={`${r.key}|${r.segment}|${i}`} className={i === 0 ? styles.totalRow : undefined}>
            <th scope="row">{r.label}</th>
            {data.segment !== 'none' && <td>{r.segment ?? (i === 0 ? '' : 'All')}</td>}
            <td>{r.stats.count}</td>
            {!time && data.measure !== 'count' && <td>{r.stats.sum}</td>}
            {data.measure !== 'count' && <td>{f(r.stats.avg === null ? null : Math.round(r.stats.avg))}</td>}
            {data.measure !== 'count' && (
              <>
                <td>{f(r.stats.min)}</td>
                <td>{f(r.stats.p25)}</td>
                <td>{f(r.stats.p50)}</td>
                <td>{f(r.stats.p75)}</td>
                <td>{f(r.stats.p90)}</td>
                <td>{f(r.stats.p95)}</td>
                <td>{f(r.stats.max)}</td>
              </>
            )}
          </tr>
        ))}
      </tbody>
    </table>
  );
}

/** "Add to dashboard" (LAUN-305): saves the page's query as a widget; the widget keeps its own copy of the query. */
function AddToDashboard({ state }: { state: InsightsState }) {
  const org = useOrgSlug();
  const list = useDashboards();
  const add = useAddWidget();
  const [open, setOpen] = useState(false);
  const [target, setTarget] = useState('');
  const [title, setTitle] = useState('');
  const [kind, setKind] = useState<'chart' | 'metric' | 'table'>('chart');
  const [done, setDone] = useState<string | null>(null);
  const editable = (list.data ?? []).filter((d) => d.canEdit);
  const chosen = target || editable[0]?.id || '';
  const query = new URLSearchParams(
    Object.entries(toApiQuery(state)).map(([k, v]) => [k, String(v)]),
  ).toString();
  const defaultTitle = `${MEASURES.find((m) => m.id === state.measure)?.label ?? 'Insight'}${
    state.slice === 'none' ? '' : ` by ${DIMS.find((x) => x.id === state.slice)?.label.toLowerCase()}`
  }`;
  return (
    <>
      <button type="button" className={ui.btn} aria-expanded={open} onClick={() => setOpen(!open)}>
        Add to dashboard
      </button>
      {open && (
        <form
          className={styles.controls}
          aria-label="Add to dashboard"
          onSubmit={(e) => {
            e.preventDefault();
            add.mutate(
              { dashboard: chosen, body: { kind, title: title.trim() || defaultTitle, query } },
              { onSuccess: (d) => setDone(d.name) },
            );
          }}
        >
          {editable.length === 0 ? (
            <p className={styles.hint}>
              You have no dashboard you can change. <Link to={`/${org}/dashboards`}>Make one</Link> first.
            </p>
          ) : (
            <>
              <label className={styles.field}>
                <span>Dashboard</span>
                <select value={chosen} onChange={(e) => setTarget(e.target.value)}>
                  {editable.map((d) => (
                    <option key={d.id} value={d.id}>
                      {d.name}
                    </option>
                  ))}
                </select>
              </label>
              <label className={styles.field}>
                <span>Widget title</span>
                <input
                  value={title}
                  placeholder={defaultTitle}
                  maxLength={100}
                  onChange={(e) => setTitle(e.target.value)}
                />
              </label>
              <label className={styles.field}>
                <span>Show as</span>
                <select value={kind} onChange={(e) => setKind(e.target.value as typeof kind)}>
                  <option value="chart">Chart</option>
                  <option value="metric">Metric</option>
                  <option value="table">Table</option>
                </select>
              </label>
              <button type="submit" className={ui.btn} disabled={add.isPending}>
                Add
              </button>
            </>
          )}
          {add.isError && <p role="alert">{dashboardError(add.error)}</p>}
          {done && <p role="status">Added to {done}.</p>}
        </form>
      )}
    </>
  );
}

/** The Insights page (LAUN-304): measure and slice the issues the caller may see. State lives in the URL. */
export function InsightsPage() {
  usePageTitle('Insights');
  const org = useOrgSlug();
  const nav = useNavigate();
  const [sp, setSp] = useSearchParams();
  const state = useMemo(() => parseState(sp), [sp]);
  const burnup = state.burnup && !isTimeMeasure(state.measure);
  const q = useInsights(state, !burnup);
  const bu = useBurnup(state, burnup);
  // keepPreviousData keeps each line's old answer while it reloads: draw the pair only when both are current.
  const buError = bu.scope.isError || bu.done.isError;
  const buStale = !buError && (bu.scope.isPlaceholderData || bu.done.isPlaceholderData);
  const buPoints = useMemo(
    () => (bu.scope.data && bu.done.data ? burnupSeries(bu.scope.data, bu.done.data) : null),
    [bu.scope.data, bu.done.data],
  );
  const teams = useTeams();
  const labels = useLabels(state.team);
  const projects = useAllProjects();
  const [full, setFull] = useState(false);
  const id = useId();

  useEffect(() => {
    if (!full) return;
    const onKey = (e: KeyboardEvent) => e.key === 'Escape' && setFull(false);
    document.addEventListener('keydown', onKey);
    return () => document.removeEventListener('keydown', onKey);
  }, [full]);

  const set = (patch: Partial<InsightsState>) => {
    const next = { ...state, ...patch };
    if (next.segment === next.slice) next.segment = 'none';
    if (!isTimeDim(next.slice)) next.cumulative = false;
    setSp(writeState(next), { replace: true });
  };
  const reset = () => setSp(writeState(defaultState), { replace: true });
  const d = q.data;
  const time = isTimeMeasure(state.measure);
  const dimOptions = (skip?: string) => DIMS.filter((x) => x.id !== skip);

  const field = (label: string, control: React.ReactNode) => (
    <label className={styles.field}>
      <span>{label}</span>
      {control}
    </label>
  );

  const toggle = (t: string) =>
    set({
      stateType: state.stateType.includes(t)
        ? state.stateType.filter((x) => x !== t)
        : [...state.stateType, t],
    });

  return (
    <div className={full ? `${styles.page} ${styles.full}` : styles.page}>
      <div className={styles.head}>
        <h1>Insights</h1>
        <div className={styles.actions}>
          <button
            type="button"
            className={ui.btn}
            onClick={() => {
              if (burnup) {
                void bu.scope.refetch();
                void bu.done.refetch();
              } else void q.refetch();
            }}
          >
            Refresh
          </button>
          <button
            type="button"
            className={ui.btn}
            disabled={!d || burnup}
            onClick={() => d && download(`insights-${state.measure}-${state.slice}.csv`, toCsv(d))}
          >
            Export CSV
          </button>
          {!burnup && <AddToDashboard state={state} />}
          <button type="button" className={ui.btn} aria-pressed={full} onClick={() => setFull(!full)}>
            {full ? 'Exit full screen' : 'Full screen'}
          </button>
        </div>
      </div>

      <form className={styles.controls} aria-label="Insight" onSubmit={(e) => e.preventDefault()}>
        {field(
          'Measure',
          <select
            value={state.measure}
            onChange={(e) => set({ measure: e.target.value as InsightsState['measure'] })}
          >
            {MEASURES.map((m) => (
              <option key={m.id} value={m.id}>
                {m.label}
              </option>
            ))}
          </select>,
        )}
        {!time && (
          <label className={styles.check}>
            <input type="checkbox" checked={burnup} onChange={(e) => set({ burnup: e.target.checked })} />
            Burn-up chart (scope and done)
          </label>
        )}
        {!burnup &&
          field(
            'Slice by',
            <select value={state.slice} onChange={(e) => set({ slice: e.target.value as Dim | 'none' })}>
              <option value="none">Nothing (one total)</option>
              {dimOptions().map((x) => (
                <option key={x.id} value={x.id}>
                  {x.label}
                </option>
              ))}
            </select>,
          )}
        {!burnup &&
          field(
            'Segment by',
            <select value={state.segment} onChange={(e) => set({ segment: e.target.value as Dim | 'none' })}>
              <option value="none">Nothing</option>
              {dimOptions(state.slice).map((x) => (
                <option key={x.id} value={x.id}>
                  {x.label}
                </option>
              ))}
            </select>,
          )}
        {(burnup || isTimeDim(state.slice) || isTimeDim(state.segment)) &&
          field(
            'Period',
            <select value={state.bucket} onChange={(e) => set({ bucket: e.target.value as Bucket })}>
              <option value="day">Day</option>
              <option value="week">Week</option>
              <option value="month">Month</option>
            </select>,
          )}
        {!burnup && isTimeDim(state.slice) && !time && (
          <label className={styles.check}>
            <input
              type="checkbox"
              checked={state.cumulative}
              onChange={(e) => set({ cumulative: e.target.checked })}
            />
            Running total (burn-up)
          </label>
        )}
      </form>

      <form className={styles.controls} aria-label="Filters" onSubmit={(e) => e.preventDefault()}>
        {field(
          'Team',
          <select
            value={state.team ?? ''}
            onChange={(e) => set({ team: e.target.value || undefined, label: undefined })}
          >
            <option value="">All teams</option>
            {teams.data?.map((t) => (
              <option key={t.id} value={t.key}>
                {t.name}
              </option>
            ))}
          </select>,
        )}
        {field(
          'Project',
          <select value={state.project ?? ''} onChange={(e) => set({ project: e.target.value || undefined })}>
            <option value="">Any project</option>
            <option value="none">No project</option>
            {projects.data?.map((p) => (
              <option key={p.id} value={p.id}>
                {p.name}
              </option>
            ))}
          </select>,
        )}
        {field(
          'Label',
          <select value={state.label ?? ''} onChange={(e) => set({ label: e.target.value || undefined })}>
            <option value="">Any label</option>
            {labels.data?.map((l) => (
              <option key={l.id} value={l.name}>
                {l.name}
              </option>
            ))}
          </select>,
        )}
        {field(
          'Priority',
          <select
            value={state.priority ?? ''}
            onChange={(e) => set({ priority: e.target.value === '' ? undefined : Number(e.target.value) })}
          >
            <option value="">Any priority</option>
            {[1, 2, 3, 4, 0].map((p) => (
              <option key={p} value={p}>
                {priorityLabel(p)}
              </option>
            ))}
          </select>,
        )}
        {field(
          'Created from (UTC)',
          <input
            type="date"
            value={state.createdFrom ?? ''}
            onChange={(e) => set({ createdFrom: e.target.value || undefined })}
          />,
        )}
        {field(
          'Created before (UTC)',
          <input
            type="date"
            value={state.createdTo ?? ''}
            onChange={(e) => set({ createdTo: e.target.value || undefined })}
          />,
        )}
        {!burnup &&
          field(
            'Completed from (UTC)',
            <input
              type="date"
              value={state.completedFrom ?? ''}
              onChange={(e) => set({ completedFrom: e.target.value || undefined })}
            />,
          )}
        {!burnup &&
          field(
            'Completed before (UTC)',
            <input
              type="date"
              value={state.completedTo ?? ''}
              onChange={(e) => set({ completedTo: e.target.value || undefined })}
            />,
          )}
        <p className={styles.hint}>
          Dates are UTC days. A &ldquo;before&rdquo; date leaves out issues from that day on.
        </p>
        {burnup && (
          <p className={styles.hint}>
            The burn-up leaves out the completed dates and the status type: they would cut the scope line.
            Canceled issues stay in the scope.
          </p>
        )}
        {!burnup && (
          <fieldset className={styles.types}>
            <legend id={`${id}-types`}>Status type</legend>
            {STATE_TYPES.map((t) => (
              <label key={t} className={styles.check}>
                <input type="checkbox" checked={state.stateType.includes(t)} onChange={() => toggle(t)} />
                {t[0]!.toUpperCase() + t.slice(1)}
              </label>
            ))}
          </fieldset>
        )}
        <label className={styles.check}>
          <input
            type="checkbox"
            checked={state.includeArchived}
            onChange={(e) => set({ includeArchived: e.target.checked })}
          />
          Include archived
        </label>
        <button type="button" className={ui.btn} onClick={reset}>
          Reset
        </button>
      </form>

      {burnup && (bu.scope.isPending || bu.done.isPending || buStale) && <SkeletonRows />}
      {burnup && (bu.scope.isError || bu.done.isError) && (
        <ErrorState
          error={(bu.scope.error ?? bu.done.error)!}
          onRetry={() => {
            void bu.scope.refetch();
            void bu.done.refetch();
          }}
        />
      )}
      {burnup && !buStale && buPoints && bu.scope.data && (
        <section aria-label="Result" aria-busy={bu.scope.isFetching || bu.done.isFetching}>
          <p className={styles.total} role="status">
            {buPoints.length
              ? `${buPoints[buPoints.length - 1]!.scope} ${bu.scope.data.unit} in scope, ${buPoints[buPoints.length - 1]!.done} done`
              : '0 issues'}{' '}
            (periods in {bu.scope.data.timeZone})
          </p>
          {[...new Set([...bu.scope.data.capped, ...(bu.done.data?.capped ?? [])])].map((c) => (
            <p key={c} className={styles.cap} role="note">
              {CAPPED[c] ?? 'A cap was reached.'}
            </p>
          ))}
          {buPoints.length ? (
            <BurnUpChart points={buPoints} unit={bu.scope.data.unit} />
          ) : (
            <p className={styles.empty}>No issues match.</p>
          )}
          <BurnUpTable points={buPoints} unit={bu.scope.data.unit} />
        </section>
      )}
      {!burnup && q.isPending && <SkeletonRows />}
      {!burnup && q.isError && <ErrorState error={q.error} onRetry={() => void q.refetch()} />}
      {!burnup && d && (
        <section aria-label="Result" aria-busy={q.isFetching}>
          <p className={styles.total} role="status">
            {d.total.count} {d.total.count === 1 ? 'issue' : 'issues'}
            {d.unit === 'points' && `, ${d.total.sum} points`}
            {time && d.total.p50 !== null && `, median ${formatValue(d.measure, d.total.p50)}`}
            {d.slice === 'created' || d.slice === 'completed' ? ` (periods in ${d.timeZone})` : ''}
          </p>
          {d.capped.map((c) => (
            <p key={c} className={styles.cap} role="note">
              {CAPPED[c] ?? 'A cap was reached.'}
            </p>
          ))}
          {time &&
            (d.points.length ? (
              <ScatterChart
                data={d}
                issueHref={(ident) => `/${org}/issue/${ident}`}
                onOpen={(url) => nav(url)}
              />
            ) : (
              <p className={styles.empty}>No issues have a value for this measure.</p>
            ))}
          {(!time || state.slice !== 'none') &&
            (d.slices.length ? (
              <BarChart
                data={d}
                href={(ref, _dim, key) =>
                  state.measure !== 'count' || state.slice === 'none'
                    ? null
                    : listLink(org, state, state.slice, ref, {
                        key,
                        bucket: d.bucket,
                        timeZone: d.timeZone,
                        cumulative: d.cumulative,
                      })
                }
                onOpen={(url) => nav(url)}
              />
            ) : (
              !time && (
                <p className={styles.empty}>
                  {state.slice === 'none'
                    ? 'Pick a slice to see a chart; the total is above.'
                    : 'No issues match.'}
                </p>
              )
            ))}
          <Table data={d} />
        </section>
      )}
    </div>
  );
}
