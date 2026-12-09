import { Fragment, useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { PersonName } from '../../ui/PersonName';
import { Link, useNavigate, useSearchParams } from 'react-router-dom';
import { useOrgSlug } from '../../api/org';
import { useMyProjectIds } from '../../api/projectMembers';
import { useProjectDependencyReads } from '../../api/projectDependencies';
import { useInitiativesByProject, type InitiativesByProject } from '../../api/initiatives';
import { useProjectStatuses } from '../../api/projectStatuses';
import { useMyPrefs, useProducts, useTeams } from '../../api/queries';
import type { Project } from '../../api/types';
import { usePageTitle } from '../../lib/documentTitle';
import { useScrollRestore } from '../../lib/backNav';
import { EmptyState, ErrorState, SkeletonRows } from '../../ui/States';
import { Logo } from '../../ui/Logo';
import { PriorityIcon } from '../../ui/Icons';
import { useToast } from '../../ui/Toast';
import { priorityLabel } from '../../lib/priority';
import { ViolatedMark } from './ProjectDependencies';
import { LabelPill } from '../../ui/LabelPill';
import ui from '../../styles/ui.module.css';
import { useFormatDay } from '../../lib/useFormatDay';
import { ProjectStatusBadge } from './ProjectStatusIcon';
import { ProjectFormDialog } from './ProjectFormDialog';
import { ProjectProgress } from './ProjectProgress';
import { groupByPriority, groupByProduct, isOverdue, todayString, type ProjectGroup } from './projects';
import { ProjectFilterBar } from './ProjectFilterBar';
import { ProjectPriorityMenu } from './ProjectPriorityMenu';
import {
  activeProjectFilters,
  COLUMNS,
  emptyProjectFilters,
  filterProjects,
  HEALTH_LABEL,
  healthOf,
  projectPriority,
  readView,
  sortBy,
  writeView,
  type ColumnId,
  type SortDir,
  type SortKey,
} from './projectsView';
import { useAllMilestones, useAllProjects, useSetProjectsPriority } from './queries';
import { ProjectTimeline } from './ProjectTimeline';
import { edgesFromReads, type TlGroup } from './timeline';
import { TimelineControls } from './TimelineControls';
import { useCycles } from '../../api/queries';
import styles from './projects.module.css';
import tl from './timeline.module.css';

/** localStorage key of the "Group by product" choice (LAUN-166). Per browser; every read and write can throw. */
export const GROUP_KEY = 'launchpad.projects.group-by-product.v1';

function readGroup(): boolean {
  try {
    return localStorage.getItem(GROUP_KEY) !== 'off';
  } catch {
    return true;
  }
}

const SORTABLE: Partial<Record<ColumnId, SortKey>> = {
  health: 'health',
  priority: 'priority',
  lead: 'lead',
  target: 'target',
  status: 'status',
};

function HealthPill({ p, today }: { p: Project; today: string }) {
  const h = healthOf(p, today);
  return <span className={`${styles.health} ${styles[`health_${h}`] ?? ''}`}>{HEALTH_LABEL[h]}</span>;
}

/** LAUN-274: what a row says about dependencies, in words: "Blocked by 2", "Blocking 1", "Dependency violated". */
function DependencyBadges({ p }: { p: Project }) {
  const d = p.dependencies;
  if (!d || d.blockedBy + d.blocks === 0) return null;
  return (
    <span className={styles.depBadges}>
      {d.blockedBy > 0 && <span className={styles.depBadge}>Blocked by {d.blockedBy}</span>}
      {d.blocks > 0 && <span className={styles.depBadge}>Blocking {d.blocks}</span>}
      {d.violated > 0 && (
        <ViolatedMark title="A project starts before the target date of the project that blocks it." />
      )}
    </span>
  );
}

function ProjectRow({
  p,
  org,
  today,
  cols,
  selected,
  onSelect,
  onContext,
}: {
  p: Project;
  org: string;
  today: string;
  cols: Set<ColumnId>;
  selected: boolean;
  onSelect: (id: string) => void;
  onContext: (e: React.MouseEvent, id: string) => void;
}) {
  const fmtDay = useFormatDay();
  return (
    <tr className={styles.tr} aria-selected={selected} onContextMenu={(e) => onContext(e, p.id)}>
      <td className={styles.selCell}>
        <input
          type="checkbox"
          aria-label={`Select ${p.name}`}
          checked={selected}
          onChange={() => onSelect(p.id)}
        />
      </td>
      <th scope="row" className={styles.nameCell}>
        <Link to={`/${org}/projects/${p.id}`} className={styles.title}>
          <Logo name={p.name} src={p.avatarUrl} emoji={p.emoji} size={20} decorative />
          <span className={styles.name}>{p.name}</span>
          {p.updateOverdue && (
            <span className={styles.overdue} title="Update overdue" role="img" aria-label="Update overdue">
              !
            </span>
          )}
        </Link>
        <DependencyBadges p={p} />
      </th>
      {cols.has('labels') && (
        <td className={`${styles.cell} ${styles.labelsCell}`}>
          <span className={styles.srOnly}>Labels: </span>
          {p.labels.length === 0 ? (
            <span className={styles.muted}>No labels</span>
          ) : (
            <span className={styles.chips}>
              {p.labels.map((l) => (
                <LabelPill key={l.id} label={l} />
              ))}
            </span>
          )}
        </td>
      )}
      {cols.has('health') && (
        <td className={styles.cell}>
          <span className={styles.srOnly}>Health: </span>
          <HealthPill p={p} today={today} />
        </td>
      )}
      {cols.has('priority') && (
        <td className={styles.cell}>
          <span className={styles.srOnly}>Priority: </span>
          <span className={`${styles.prioCell} ${projectPriority(p) === 0 ? styles.muted : ''}`}>
            <PriorityIcon priority={projectPriority(p)} />
            {priorityLabel(projectPriority(p))}
          </span>
        </td>
      )}
      {cols.has('lead') && (
        <td className={`${styles.cell} ${styles.lead}`}>
          <span className={styles.srOnly}>Lead: </span>
          {p.lead ? <PersonName person={p.lead} /> : <span className={styles.muted}>No lead</span>}
        </td>
      )}
      {cols.has('target') && (
        <td className={`${styles.cell} ${isOverdue(p, today) ? styles.overdue : styles.dates}`}>
          {p.targetDate ? (
            <>
              <span className={styles.srOnly}>Target date </span>
              {fmtDay(p.targetDate)}
              {isOverdue(p, today) && <span className={styles.srOnly}> (overdue)</span>}
            </>
          ) : (
            <span className={styles.muted}>No target date</span>
          )}
        </td>
      )}
      {cols.has('status') && (
        <td className={styles.cell}>
          <span className={styles.srOnly}>Status: </span>
          <ProjectStatusBadge status={p.status} className={styles.state} />
        </td>
      )}
      {cols.has('progress') && (
        <td className={styles.cell}>
          <span className={styles.srOnly}>Progress: </span>
          <ProjectProgress project={p} />
        </td>
      )}
    </tr>
  );
}

function ProjectTable({
  groups,
  rows,
  org,
  today,
  cols,
  sort,
  dir,
  onSort,
  selected,
  onSelect,
  onSelectAll,
  onContext,
}: {
  selected: Set<string>;
  onSelect: (id: string) => void;
  onSelectAll: (on: boolean) => void;
  onContext: (e: React.MouseEvent, id: string) => void;
  groups: ProjectGroup[] | null;
  rows: Project[];
  org: string;
  today: string;
  cols: Set<ColumnId>;
  sort: SortKey;
  dir: SortDir;
  onSort: (key: SortKey, dir: SortDir) => void;
}) {
  const sortHead = (key: SortKey, label: string) => {
    const on = sort === key;
    return (
      <th scope="col" aria-sort={on ? (dir === 'asc' ? 'ascending' : 'descending') : undefined}>
        <button
          type="button"
          className={styles.sortBtn}
          onClick={() => onSort(key, on && dir === 'asc' ? 'desc' : 'asc')}
        >
          {label}
          <span aria-hidden="true" className={styles.sortArrow}>
            {on ? (dir === 'asc' ? '\u2191' : '\u2193') : ''}
          </span>
        </button>
      </th>
    );
  };
  const plainHead = (label: string) => <th scope="col">{label}</th>;
  const span = 2 + cols.size;
  const allOn = rows.length > 0 && rows.every((p) => selected.has(p.id));
  const rowProps = { org, today, cols, onSelect, onContext };
  return (
    <table className={styles.table} aria-label="Projects">
      <thead className={styles.thead}>
        <tr>
          <th scope="col" className={styles.selCell}>
            <input
              type="checkbox"
              aria-label="Select all projects"
              checked={allOn}
              onChange={(e) => onSelectAll(e.target.checked)}
            />
          </th>
          {sortHead('name', 'Name')}
          {COLUMNS.filter((c) => cols.has(c.id)).map((c) => {
            const key = SORTABLE[c.id];
            return key ? (
              <Fragment key={c.id}>{sortHead(key, c.label)}</Fragment>
            ) : (
              <Fragment key={c.id}>{plainHead(c.label)}</Fragment>
            );
          })}
        </tr>
      </thead>
      {groups ? (
        groups.map((g) => (
          <tbody key={g.id || 'none'} aria-labelledby={`pg-${g.id || 'none'}`}>
            <tr className={styles.groupRow}>
              <th colSpan={span} scope="rowgroup" id={`pg-${g.id || 'none'}`} className={styles.groupHead}>
                <h2 className={styles.groupH2}>
                  {g.name} <span className={styles.groupCount}>{g.projects.length}</span>
                </h2>
              </th>
            </tr>
            {g.projects.map((p) => (
              <ProjectRow key={p.id} p={p} selected={selected.has(p.id)} {...rowProps} />
            ))}
          </tbody>
        ))
      ) : (
        <tbody>
          {rows.map((p) => (
            <ProjectRow key={p.id} p={p} selected={selected.has(p.id)} {...rowProps} />
          ))}
        </tbody>
      )}
    </table>
  );
}

/** `/:org/projects` (LAUN-119): every live project with its status, lead, target date and progress. */
export function ProjectListPage() {
  const org = useOrgSlug();
  const navigate = useNavigate();
  const q = useAllProjects();
  const products = useProducts();
  const statuses = useProjectStatuses();
  const scrollRef = useScrollRestore<HTMLDivElement>('projects');
  const teams0 = useTeams();
  const [view, setView] = useState(readView);
  // The label filter lives in the address (?label=id,id), so a filtered list can be linked (LAUN-194).
  const [params, setParams] = useSearchParams();
  const labelParam = params.get('label') ?? '';
  const urlLabels = useMemo(() => labelParam.split(',').filter(Boolean), [labelParam]);
  const withLabels = useMemo(() => ({ ...view.filters, labels: urlLabels }), [view.filters, urlLabels]);
  const [grouping, setGrouping] = useState(readGroup);
  const [creating, setCreating] = useState(false);
  const [clearN, setClearN] = useState(0);
  // LAUN-275: row selection, the priority menu (right click or the `p` key) and the bulk set.
  const [selected, setSelected] = useState<Set<string>>(new Set());
  const [menu, setMenu] = useState<{ x: number; y: number; ids: string[] } | null>(null);
  const bulkRef = useRef<HTMLButtonElement>(null);
  const setPriority = useSetProjectsPriority();
  const toast = useToast();
  const today = todayString();
  usePageTitle('Projects');
  const timeline = view.layout === 'timeline';
  const milestones = useAllMilestones(timeline);
  const cycleTeams = useMemo(() => (teams0.data ?? []).filter((t) => t.cyclesEnabled), [teams0.data]);
  const cycles = useCycles(
    view.tlCycleTeam || undefined,
    timeline && cycleTeams.some((t) => t.key === view.tlCycleTeam),
  );
  const show = useMemo(() => new Set(view.tlShow), [view.tlShow]);
  // LAUN-369: dependency edges (only while the layer is on) and the group options of the timeline.
  const allProjects = useMemo(() => q.data ?? [], [q.data]);
  const hasDependencyData = allProjects.some((p) => p.dependencies.blocks + p.dependencies.blockedBy > 0);
  const depReads = useProjectDependencyReads(allProjects, timeline && show.has('dependencies'));
  const depEdges = useMemo(() => edgesFromReads(depReads), [depReads]);
  const initiatives = useInitiativesByProject(timeline && view.tlGroup === 'initiative');
  // Hold the last complete initiative map while a read is pending or failed, so rows never flicker into "No initiative".
  const lastInitiatives = useRef<{ org: string; map: InitiativesByProject['map'] } | null>(null);
  const wantInitiatives = timeline && view.tlGroup === 'initiative';
  const initiativesReady = wantInitiatives && !initiatives.pending && !initiatives.failed;
  if (!wantInitiatives) lastInitiatives.current = null;
  else if (initiativesReady) lastInitiatives.current = { org, map: initiatives.map };
  const held = lastInitiatives.current?.org === org ? lastInitiatives.current.map : null;
  const initiativeMap = initiativesReady ? initiatives.map : held;
  // With no usable map the timeline stays ungrouped (pending, failed or no initiative at all).
  const tlGroup: TlGroup = view.tlGroup === 'initiative' && !initiativeMap ? 'none' : view.tlGroup;
  const groupOptions = useMemo(
    () => ({
      statusPosition: new Map((statuses.data ?? []).map((s, i) => [s.id, i])),
      initiativesOf: initiativeMap ?? undefined,
    }),
    [statuses.data, initiativeMap],
  );

  const changeView = useCallback((next: typeof view) => {
    setView(next);
    writeView(next);
  }, []);
  const onFilters = useCallback(
    (next: typeof filters) => {
      const { labels, ...rest } = next;
      changeView({ ...view, filters: { ...rest, labels: [] } });
      if (labels.join(',') !== labelParam) {
        const sp = new URLSearchParams(params);
        if (labels.length) sp.set('label', labels.join(','));
        else sp.delete('label');
        setParams(sp, { replace: true });
      }
    },
    [changeView, view, labelParam, params, setParams],
  );
  const onSort = (sort: SortKey, dir: SortDir) => changeView({ ...view, sort, dir });
  const cols = useMemo(() => new Set<ColumnId>(view.columns), [view.columns]);
  // A remembered status filter may name a status that is gone (or an old kind word): drop it once the list is known.
  // A remembered team filter may name a team the person no longer sees (decisions-T20 #71) or one that is gone:
  // drop it the same way, so the chip never names it. Until the visible list is known (loading, or the read
  // failed) no remembered team is used or shown. The stored view is per browser, so it may come from another org.
  const teams = useTeams();
  const filters = useMemo(() => {
    let f = withLabels;
    if (statuses.data) {
      const known = new Set(statuses.data.map((s) => s.id));
      f = { ...f, states: f.states.filter((s) => known.has(s)) };
    }
    const visible = new Set(teams.isSuccess ? teams.data.map((t) => t.key.toLowerCase()) : []);
    f = { ...f, teams: f.teams.filter((k) => visible.has(k.toLowerCase())) };
    return f;
  }, [withLabels, statuses.data, teams.isSuccess, teams.data]);

  const all = q.data ?? [];
  const productTeamKeys = useMemo(
    () => new Map((products.data ?? []).map((p) => [p.slug, p.teamKeys])),
    [products.data],
  );
  const { nameDisplay } = useMyPrefs();
  // LAUN-357: "My projects" (?mine=1) keeps the projects the person is a member of (GET /projects?member=me).
  const mine = params.get('mine') === '1';
  const myIds = useMyProjectIds(mine);
  const rows = useMemo(() => {
    const kept = filterProjects(q.data ?? [], filters, productTeamKeys);
    const scoped = mine ? kept.filter((p) => myIds.data?.has(p.id) ?? false) : kept;
    return sortBy(scoped, view.sort, view.dir, today, nameDisplay);
  }, [q.data, filters, view.sort, view.dir, productTeamKeys, today, nameDisplay, mine, myIds.data]);

  // A failed or empty products read leaves the list flat, as before products existed.
  const hasProducts = (products.data?.length ?? 0) > 0;
  const byPriority = view.groupBy === 'priority';
  const groups = useMemo(() => {
    if (byPriority) return groupByPriority(rows);
    return hasProducts && grouping ? groupByProduct(rows, products.data ?? []) : null;
  }, [byPriority, hasProducts, grouping, rows, products.data]);

  // Selection of rows that left the list (a filter, a refetch) is dropped.
  useEffect(() => {
    setSelected((cur) => {
      const live = new Set(rows.map((p) => p.id));
      const next = new Set([...cur].filter((id) => live.has(id)));
      return next.size === cur.size ? cur : next;
    });
  }, [rows]);
  const onSelect = useCallback(
    (id: string) =>
      setSelected((cur) => {
        const next = new Set(cur);
        if (!next.delete(id)) next.add(id);
        return next;
      }),
    [],
  );
  const onSelectAll = useCallback(
    (on: boolean) => setSelected(on ? new Set(rows.map((p) => p.id)) : new Set()),
    [rows],
  );
  // Right click on a row: the menu changes the whole selection when the row is in it, else that row alone.
  const onContext = useCallback(
    (e: React.MouseEvent, id: string) => {
      // The name link keeps the browser's own menu (open in a new tab, copy the link).
      if ((e.target as HTMLElement).closest('a')) return;
      e.preventDefault();
      let x = e.clientX;
      let y = e.clientY;
      if (x === 0 && y === 0) {
        // A keyboard contextmenu (the Menu key, Shift+F10) has no pointer: open at the row.
        const r = e.currentTarget.getBoundingClientRect();
        x = r.left + 40;
        y = r.bottom;
      }
      setMenu({ x, y, ids: selected.has(id) ? [...selected] : [id] });
    },
    [selected],
  );
  const openBulkMenu = useCallback(() => {
    const r = bulkRef.current?.getBoundingClientRect();
    setMenu({ x: r?.left ?? 80, y: (r?.bottom ?? 120) + 4, ids: [...selected] });
  }, [selected]);
  // `p` opens the priority menu for the selection (like the issue list); not while typing or in a dialog.
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== 'p' || e.ctrlKey || e.metaKey || e.altKey || e.shiftKey || selected.size === 0) return;
      const t = e.target as HTMLElement | null;
      if (
        t &&
        (t.isContentEditable ||
          (/^(INPUT|TEXTAREA|SELECT)$/.test(t.tagName) && (t as HTMLInputElement).type !== 'checkbox'))
      )
        return;
      if (document.querySelector('[role="dialog"], [role="menu"]')) return;
      e.preventDefault();
      openBulkMenu();
    };
    document.addEventListener('keydown', onKey);
    return () => document.removeEventListener('keydown', onKey);
  }, [selected, openBulkMenu]);

  async function applyPriority(priority: number) {
    const ids = menu?.ids ?? [];
    setMenu(null);
    if (ids.length === 0) return;
    try {
      const { failed, total } = await setPriority.mutateAsync({ ids, priority });
      const what = `${priorityLabel(priority)} on ${total} ${total === 1 ? 'project' : 'projects'}`;
      if (failed === 0) toast.show(`Priority set: ${what}.`);
      else toast.show(`Could not set the priority on ${failed} of ${total} projects.`, { kind: 'error' });
    } catch {
      toast.show('Could not set the priority. Try again.', { kind: 'error' });
    }
  }
  // The shared priority of the chosen projects, shown as "current" in the menu.
  const menuCurrent = useMemo(() => {
    if (!menu) return undefined;
    const vals = new Set((q.data ?? []).filter((p) => menu.ids.includes(p.id)).map(projectPriority));
    return vals.size === 1 ? [...vals][0] : undefined;
  }, [menu, q.data]);

  function setGroup(on: boolean) {
    setGrouping(on);
    try {
      localStorage.setItem(GROUP_KEY, on ? 'on' : 'off');
    } catch {
      /* not remembered */
    }
  }

  const timelineShown = timeline && q.isSuccess && all.length > 0 && rows.length > 0;

  const newButton = (
    <button type="button" className={`${ui.btn} ${ui.primary}`} onClick={() => setCreating(true)}>
      New project
    </button>
  );

  let body;
  if (q.isPending) body = <SkeletonRows />;
  else if (q.isError)
    body = <ErrorState error={q.error} onRetry={() => void q.refetch()} title="Could not load projects" />;
  else if (mine && myIds.isPending) body = <SkeletonRows />;
  else if (mine && myIds.isError)
    body = (
      <ErrorState
        error={myIds.error}
        onRetry={() => void myIds.refetch()}
        title="Could not load your projects"
      />
    );
  else if (all.length === 0)
    body = (
      <EmptyState title="No projects yet">
        <p>A project groups issues toward one goal.</p>
        {newButton}
      </EmptyState>
    );
  else if (rows.length === 0)
    body = (
      <EmptyState title="No projects match">
        <p>
          {mine
            ? 'None of the projects you are a member of fits these filters.'
            : 'No project fits these filters.'}
        </p>
        <button
          type="button"
          className={`${ui.btn} ${ui.ghost}`}
          onClick={() => {
            setClearN((n) => n + 1);
            onFilters({ ...emptyProjectFilters });
          }}
        >
          Clear filters
        </button>
      </EmptyState>
    );
  else if (timeline)
    body = (
      <ProjectTimeline
        projects={rows}
        milestones={milestones.data ?? []}
        cycles={cycles.data ?? []}
        org={org}
        today={today}
        zoom={view.zoom}
        group={tlGroup}
        show={show}
        dependencies={depEdges}
        groupOptions={groupOptions}
      />
    );
  else
    body = (
      <>
        {groups && !byPriority && (
          <p className={styles.groupHint}>
            A project with teams in several products appears under the product with most of them.
          </p>
        )}
        <ProjectTable
          groups={groups}
          rows={rows}
          org={org}
          today={today}
          cols={cols}
          sort={view.sort}
          dir={view.dir}
          onSort={onSort}
          selected={selected}
          onSelect={onSelect}
          onSelectAll={onSelectAll}
          onContext={onContext}
        />
      </>
    );

  return (
    <div className={styles.page}>
      <div className={styles.head}>
        <h1 className={styles.h1}>Projects</h1>
        {q.isSuccess && all.length > 0 && (
          <span className={styles.sub}>
            {activeProjectFilters(filters) > 0 ? `${rows.length} of ${all.length}` : all.length}
          </span>
        )}
        <span className={styles.headSpacer} />
        {all.length > 0 && (
          <div className={tl.seg} role="group" aria-label="Layout">
            {(['table', 'timeline'] as const).map((l) => (
              <button
                key={l}
                type="button"
                className={tl.segBtn}
                aria-pressed={view.layout === l}
                onClick={() => changeView({ ...view, layout: l })}
              >
                {l === 'table' ? 'Table' : 'Timeline'}
              </button>
            ))}
          </div>
        )}
        {all.length > 0 && !timeline && (
          <label className={styles.groupToggle}>
            <input
              type="checkbox"
              checked={byPriority}
              onChange={(e) => changeView({ ...view, groupBy: e.target.checked ? 'priority' : 'product' })}
            />
            Group by priority
          </label>
        )}
        {all.length > 0 && (
          <label className={styles.groupToggle}>
            <input
              type="checkbox"
              checked={mine}
              onChange={(e) => {
                const sp = new URLSearchParams(params);
                if (e.target.checked) sp.set('mine', '1');
                else sp.delete('mine');
                setParams(sp, { replace: true });
              }}
            />
            My projects
          </label>
        )}
        {hasProducts && all.length > 0 && !byPriority && !timeline && (
          <label className={styles.groupToggle}>
            <input type="checkbox" checked={grouping} onChange={(e) => setGroup(e.target.checked)} />
            Group by product
          </label>
        )}
        {all.length > 0 && (
          <button
            type="button"
            className={`${ui.btn} ${ui.ghost}`}
            aria-expanded={!view.collapsed}
            aria-controls="projects-controls"
            onClick={() => changeView({ ...view, collapsed: !view.collapsed })}
          >
            {view.collapsed
              ? `Show controls${activeProjectFilters(filters) > 0 ? ` (${activeProjectFilters(filters)})` : ''}`
              : 'Hide controls'}
          </button>
        )}
        {q.isSuccess && all.length > 0 && newButton}
      </div>
      <div id="projects-controls" hidden={view.collapsed}>
        {q.isSuccess && all.length > 0 && (
          <ProjectFilterBar
            clearSignal={clearN}
            filters={filters}
            onFilters={onFilters}
            columns={view.columns}
            onColumns={(columns) => changeView({ ...view, columns })}
            sort={view.sort}
            dir={view.dir}
            onSort={onSort}
          />
        )}
        {q.isSuccess && all.length > 0 && timeline && (
          <TimelineControls
            zoom={view.zoom}
            onZoom={(zoom) => changeView({ ...view, zoom })}
            group={view.tlGroup}
            onGroup={(tlGroup) => changeView({ ...view, tlGroup })}
            cycleTeam={cycleTeams.some((t) => t.key === view.tlCycleTeam) ? view.tlCycleTeam : ''}
            onCycleTeam={(tlCycleTeam) => changeView({ ...view, tlCycleTeam })}
            teams={cycleTeams}
            show={view.tlShow}
            onShow={(tlShow) => changeView({ ...view, tlShow })}
            hasDependencyData={hasDependencyData}
            onToday={() => {
              const el = document.querySelector<HTMLElement>('[data-testid="timeline-today"]');
              el?.scrollIntoView?.({ inline: 'center', block: 'nearest' });
            }}
          />
        )}
      </div>
      {selected.size > 0 && (
        <div className={styles.bulkBar} role="region" aria-label="Selected projects">
          <span>{selected.size} selected</span>
          <button
            ref={bulkRef}
            type="button"
            className={`${ui.btn} ${ui.ghost}`}
            onClick={() => (menu ? setMenu(null) : openBulkMenu())}
          >
            Set priority
          </button>
          <button type="button" className={`${ui.btn} ${ui.ghost}`} onClick={() => setSelected(new Set())}>
            Clear selection
          </button>
        </div>
      )}
      {timelineShown ? (
        body
      ) : (
        <div ref={scrollRef} className={styles.scroll}>
          {body}
        </div>
      )}
      {menu && (
        <ProjectPriorityMenu
          x={menu.x}
          y={menu.y}
          title={`Set priority for ${menu.ids.length} ${menu.ids.length === 1 ? 'project' : 'projects'}`}
          current={menuCurrent}
          onPick={(v) => void applyPriority(v)}
          onClose={() => setMenu(null)}
          ignore={bulkRef}
        />
      )}
      {creating && (
        <ProjectFormDialog
          onClose={() => setCreating(false)}
          onSaved={(p) => void navigate(`/${org}/projects/${p.id}`)}
        />
      )}
    </div>
  );
}
