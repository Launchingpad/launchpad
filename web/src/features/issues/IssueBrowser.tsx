import {
  useCallback,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type KeyboardEvent as ReactKeyboardEvent,
  type PointerEvent as ReactPointerEvent,
  type ReactNode,
} from 'react';
import { useLocation, useNavigate } from 'react-router-dom';
import { SaveViewDialog } from '../views/SaveViewDialog';
import { useCreateView } from '../views/queries';
import { toConfig } from '../views/viewConfig';
import { isTypingTarget, modalOpen } from '../../lib/hotkeys';
import { isApple } from '../../lib/platform';
import { useOrgSlug } from '../../api/org';
import {
  useAllStates,
  useBulkSubscription,
  useIssuesInfinite,
  useLabels,
  useMembers,
  useTeams,
  useMyPrefs,
} from '../../api/queries';
import { useAllProjects, useMilestones } from '../projects/queries';
import { MILESTONE_COLOR, MILESTONE_GLYPH, milestoneStatus, sortMilestones } from '../projects/milestones';
import type { Issue } from '../../api/types';
import { groupByState, boardGroups, type Group } from '../../lib/group';
import { groupByFocus, type FocusSets } from './myIssues';
import { useHotkeys } from '../../lib/hotkeys';
import { EmptyState, ErrorState, SkeletonRows, Spinner } from '../../ui/States';
import { StatusIcon } from '../../ui/Icons';
import { FilterBar } from './FilterBar';
import { IssueRow } from './IssueRow';
import { BoardView } from './BoardView';
import { Swimlanes, laneColumns, laneId, spendSelection } from './Swimlanes';
import { ColumnsControl } from './ColumnsControl';
import { applyColumns, entriesOf } from './boardColumns';
import { defaultColumns, type ColumnPrefs } from './viewPrefs';
import { DisplayControl } from './DisplayControl';
import { Points } from './Points';
import { useGroupLookups } from './groupLookups';
import {
  defaultDisplay,
  extraGroups,
  laneGroups,
  LANE_NAMES,
  filterIssues,
  orderGroups,
  orderName,
  EXTRA_GROUP_NAMES,
  type DisplayOptions,
} from './displayOptions';
import { useListDrag } from './listDrag';
import { stepPlacement } from './listDropTarget';
import { activeFilterCount, type GroupKey, type IssueApiQuery, type IssueFilters } from './filters';
import { useIssueActions } from './actions';
import { useIssueUndo } from './useIssueUndo';
import { useToast } from '../../ui/Toast';
import { useUi } from '../shell/ui-context';
import { QuickPicker, type QuickKind } from './QuickPicker';
import { MoveIssueDialog } from './MoveIssueDialog';
import { nextPageStep, useScrollRestore } from '../../lib/backNav';
import ui from '../../styles/ui.module.css';
import styles from './issues.module.css';

type Quick = QuickKind | null;

const SORT_NAMES = {
  updated: 'Updated',
  created: 'Created',
  priority: 'Priority',
  manual: 'Manual',
} as const;

/**
 * The filter bar, the list or board, selection, hotkeys and bulk pickers.
 * The issues pages and the cycle page (LAUN-18) both render it; each owns
 * where `filters` live (the URL) and what `extra` narrows the query to.
 */
export function IssueBrowser({
  filters,
  onChange,
  onResetView,
  columns = defaultColumns,
  onColumnsChange,
  display = defaultDisplay,
  onDisplayChange,
  extra,
  title,
  tabs,
  focus,
  lockAssignee,
  lockTeam,
  lockProduct,
  lockProject,
  scopeTeams,
  blocked,
  emptyTitle,
  emptyNone,
  saveAsView,
}: {
  filters: IssueFilters;
  onChange: (f: IssueFilters) => void;
  /** LAUN-109: set while this place has a remembered or non-default view; the "Reset view" button calls it. */
  onResetView?: () => void;
  /** LAUN-163: the board's column choices of this place, and the way to remember a change. */
  columns?: ColumnPrefs;
  onColumnsChange?: (c: ColumnPrefs) => void;
  /** LAUN-289: the display options of this place (decisions-T85), and the way to remember a change. */
  display?: DisplayOptions;
  onDisplayChange?: (d: DisplayOptions) => void;
  /** Extra API parameters, such as `cycle`. */
  extra?: Partial<IssueApiQuery>;
  /** The page heading (the cycle page has its own head). */
  title?: ReactNode;
  /** LAUN-292: a row under the heading (the My issues tabs). It stays on a narrow screen. */
  tabs?: ReactNode;
  /** LAUN-292: undefined: group by status. Sets: group the list in focus order. null: the sets are loading. */
  focus?: FocusSets | null;
  lockAssignee?: boolean;
  lockTeam?: string;
  /** The product is fixed by `extra` (the product page): no Product chip. */
  lockProduct?: boolean;
  lockProject?: boolean;
  /** Team keys whose states make the columns and the Status chip (the product page, LAUN-65). */
  scopeTeams?: string[];
  /** Shown in place of the rows (for example: the org has no team). */
  blocked?: ReactNode;
  /** The empty state when nothing is filtered: its title and its action. */
  emptyTitle: string;
  emptyNone?: ReactNode;
  /**
   * LAUN-253: offer "Save as view" (button and Option+V). Default: on, unless `extra` narrows the query (a cycle, a
   * product or a project page: a saved view could not hold that part).
   */
  saveAsView?: boolean;
}) {
  const { openCreate } = useUi();
  const org = useOrgSlug();
  const nav = useNavigate();
  const canSaveView = (saveAsView ?? extra === undefined) && !blocked;
  const [savingView, setSavingView] = useState(false);
  const createView = useCreateView();
  // LAUN-253: Option+V saves the current filters as a view. The physical key, because Option+V types a symbol on a Mac.
  useEffect(() => {
    if (!canSaveView) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.defaultPrevented || e.isComposing || !e.altKey || e.metaKey || e.ctrlKey || e.code !== 'KeyV')
        return;
      if (isTypingTarget(e.target) || modalOpen()) return;
      e.preventDefault();
      setSavingView(true);
    };
    document.addEventListener('keydown', onKey);
    return () => document.removeEventListener('keydown', onKey);
  }, [canSaveView]);
  const setFilters = onChange;
  // LAUN-371: Ctrl/Cmd+F filters THIS list: it focuses the list's own search box instead of the browser's find bar.
  // A second press while the box has focus (or with no box on the page) is left to the browser.
  useEffect(() => {
    if (blocked) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.defaultPrevented || e.isComposing || e.altKey || e.shiftKey || e.key.toLowerCase() !== 'f')
        return;
      // Command on a Mac (Ctrl+F is cursor-forward in a text field there), Ctrl elsewhere.
      if (isApple() ? !e.metaKey || e.ctrlKey : !e.ctrlKey || e.metaKey) return;
      // A text field (a filter popover input, an inline edit) keeps its key; so does a second press in the box.
      if (isTypingTarget(e.target) || modalOpen()) return;
      const box = document.querySelector<HTMLInputElement>('input[data-quick-filter]');
      if (!box || document.activeElement === box) return;
      e.preventDefault();
      box.focus();
      box.select();
    };
    document.addEventListener('keydown', onKey);
    return () => document.removeEventListener('keydown', onKey);
  }, [blocked]);
  const q = useIssuesInfinite(filters, extra);
  // LAUN-90: Back may need more pages than the first fetch to reach the saved offset: load them (at most 10).
  // Read the flags in render (TanStack tracks the fields a component reads while it renders; a field read only
  // inside the callback would not re-render the component, and the callback would see stale values).
  const { hasNextPage: more, isFetchingNextPage: moreBusy, isFetchNextPageError: moreFailed } = q;
  const pagesLoaded = q.data?.pages.length ?? 0;
  const { key: entry, pathname } = useLocation();
  const asked = useRef('');
  const scrollRef = useScrollRestore<HTMLDivElement>('issues', undefined, filters.view !== 'board', () => {
    const step = nextPageStep({
      hasNextPage: more,
      failed: moreFailed,
      busy: moreBusy,
      pages: pagesLoaded,
      asked: asked.current,
      entry,
    });
    if (step.fetch) {
      asked.current = `${entry}|${pagesLoaded}`;
      void q.fetchNextPage();
    }
    return step.wait;
  });
  const { states: allStates, teams: allTeams } = useAllStates();
  const scopeKey = scopeTeams?.join(',');
  const states = useMemo(() => {
    if (scopeTeams === undefined) return allStates;
    const keys = new Set((scopeKey ?? '').toLowerCase().split(',').filter(Boolean));
    const ids = new Set(allTeams.filter((t) => keys.has(t.key.toLowerCase())).map((t) => t.id));
    return allStates.filter((s) => ids.has(s.teamId));
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [allStates, allTeams, scopeKey]);
  // LAUN-236, LAUN-237: Cmd/Ctrl+Z on the board and the list, one hook. Another team, product, cycle or project,
  // or the other view: a new stack.
  const undo = useIssueUndo({
    view: filters.view === 'board' ? 'board' : 'list',
    // The path too: All issues and My issues are the same page instance (LAUN-237 review).
    scope: `${org}|${pathname}|${lockAssignee ? 'mine' : ''}|${lockTeam ?? filters.team ?? ''}|${scopeKey ?? ''}|${JSON.stringify(extra ?? {})}`,
  });
  const actions = useIssueActions(undefined, undo.recorder);
  const loaded = useMemo(() => q.data?.pages.flatMap((p) => p.items) ?? [], [q.data]);
  // LAUN-289: sub-issues and old finished issues leave the page before it is grouped.
  const issues = useMemo(() => filterIssues(loaded, display), [loaded, display]);
  const board = filters.view === 'board';
  // LAUN-171: what the board's columns are. The list always groups by state.
  // LAUN-279: the milestone group exists on the project page only (the list too); anywhere else it falls back to status.
  const milestoneProject = lockProject ? extra?.project : undefined;
  const kind: GroupKey =
    filters.group === 'milestone' && !milestoneProject
      ? 'state'
      : board
        ? filters.group
        : filters.group === 'milestone'
          ? 'milestone'
          : 'state';
  const members = useMembers();
  const nameDisplay = useMyPrefs().nameDisplay;
  const labelList = useLabels(lockTeam ?? filters.team, board && kind === 'label');
  const projectList = useAllProjects(board && kind === 'project');
  // LAUN-289: a display-only grouping (none, team, parent issue) and the new orders. No drag, no hidden columns.
  const extraKind = display.group === 'default' ? undefined : display.group;
  // LAUN-401: swimlanes need a plain state board (the lanes are display only); the cycle property needs the cycle names.
  const laneKind =
    board && kind === 'state' && !extraKind && display.lanes !== 'none' ? display.lanes : undefined;
  const needCycles =
    extraKind === 'cycle' ||
    laneKind === 'cycle' ||
    (board ? display.cardProps : display.rowProps).includes('cycle');
  const lookups = useGroupLookups(issues, needCycles ? 'cycle' : extraKind);
  const manualOn = filters.sort === 'manual' && display.order === 'default';
  // The list loads in pages: a page-side order (or a reverse) is exact for the loaded issues only.
  const sortLabel =
    orderName(filters.sort, display, SORT_NAMES) +
    (!board && more && (display.order !== 'default' || display.reverse) ? ' (loaded issues)' : '');
  // The position of each state name, as the groups use it: Order by Status agrees with the columns.
  const statePos = useMemo(() => {
    const m = new Map<string, number>();
    for (const s of states) m.set(s.name, Math.min(m.get(s.name) ?? Infinity, s.position));
    return m;
  }, [states]);
  const groupDefault = () => onDisplayChange?.({ ...display, group: 'default' });
  const backToManual = () => {
    if (display.order !== 'default') onDisplayChange?.({ ...display, order: 'default' });
    setFilters({ ...filters, sort: 'manual' });
  };
  const milestoneList = useMilestones(milestoneProject ?? '', kind === 'milestone');
  const milestoneSource = useMemo(
    () =>
      sortMilestones(milestoneList.data ?? []).map((m) => ({
        id: m.id,
        name: m.name,
        type: MILESTONE_GLYPH[milestoneStatus(m)],
        color: MILESTONE_COLOR[milestoneStatus(m)],
      })),
    [milestoneList.data],
  );
  const baseGroups = useMemo(
    () =>
      extraKind
        ? extraGroups(extraKind, issues, lookups)
        : board || (kind === 'milestone' && !focus)
          ? boardGroups(
              kind,
              issues,
              {
                states,
                members: members.data ?? [],
                labels: labelList.data ?? [],
                projects: projectList.data ?? [],
                milestones: milestoneSource,
                nameDisplay,
              },
              filters.sort,
            ).filter(
              (g) => board || g.issues.length > 0,
            ) /* Manual: the server's order; Priority: sorted here; the list shows no empty group */
          : focus
            ? groupByFocus(issues, focus, filters.sort)
            : groupByState(issues, states, filters.sort),
    [
      extraKind,
      lookups,
      board,
      kind,
      issues,
      states,
      members.data,
      labelList.data,
      projectList.data,
      milestoneSource,
      filters.sort,
      focus,
      nameDisplay,
    ],
  );
  const groups = useMemo(
    () => orderGroups(baseGroups, { ...display, reverse: display.reverse && !manualOn }, statePos),
    [baseGroups, display, manualOn, statePos],
  );
  // LAUN-163: hidden columns leave the board, the keyboard walk, the selection and the drag. Their cards still count
  // in `hiddenIssues` and in every column's own count.
  const {
    shown: boardShownColumns,
    hiddenColumns,
    hiddenIssues,
  } = useMemo(
    () =>
      board && !extraKind
        ? applyColumns(groups, columns, kind)
        : { shown: groups, hiddenColumns: 0, hiddenIssues: 0 },
    [board, extraKind, groups, columns, kind],
  );
  // LAUN-401: the swimlanes and which are folded (in memory; the keyboard walk skips a folded lane).
  const [closedLanes, setClosedLanes] = useState<ReadonlySet<string>>(new Set());
  const laneList = useMemo(
    () =>
      laneKind
        ? laneGroups(
            laneKind,
            boardShownColumns.flatMap((c) => c.issues),
            lookups,
          )
        : [],
    [laneKind, boardShownColumns, lookups],
  );
  // The walk order is the screen order: with lanes, lane by lane and column by column, folded lanes left out.
  const flat = useMemo(
    () =>
      laneKind
        ? laneList
            .filter((l) => !closedLanes.has(laneId(laneKind, l.key)))
            .flatMap((l) => laneColumns(l, boardShownColumns).flatMap((c) => c.issues))
        : boardShownColumns.flatMap((g) => g.issues),
    [laneKind, laneList, closedLanes, boardShownColumns],
  );

  const [focusedId, setFocusedId] = useState<string | null>(null);
  // Folding a lane that holds the focused card clears the card focus (the card is gone from the screen); the lane's
  // header button keeps the keyboard focus (Swimlanes focuses it), so the next j or k starts from the walk's end.
  const toggleLane = useCallback(
    (id: string) => {
      const lane = laneKind ? laneList.find((l) => laneId(laneKind, l.key) === id) : undefined;
      if (lane && !closedLanes.has(id))
        setFocusedId((cur) => (cur && lane.issues.some((i) => i.id === cur) ? null : cur));
      setClosedLanes((c) => {
        const n = new Set(c);
        if (n.has(id)) n.delete(id);
        else n.add(id);
        return n;
      });
    },
    [laneKind, laneList, closedLanes],
  );
  const [selected, setSelected] = useState<Set<string>>(new Set());
  const [quick, setQuick] = useState<Quick>(null);
  // LAUN-16: on a narrow screen the checkboxes show only in select mode (or once something is selected).
  const [selectMode, setSelectMode] = useState(false);
  const selecting = selectMode || selected.size > 0;

  // Drop selection of rows that left the list (filter change, another tab).
  useEffect(() => {
    setSelected((s) => {
      const ids = new Set(flat.map((i) => i.id));
      const next = new Set([...s].filter((id) => ids.has(id)));
      return next.size === s.size ? s : next;
    });
  }, [flat]);

  // Infinite scroll. The board needs every card, so it keeps loading.
  const sentinel = useRef<HTMLDivElement>(null);
  const { hasNextPage, isFetchingNextPage, fetchNextPage } = q;
  useEffect(() => {
    const el = sentinel.current;
    if (!el || !hasNextPage || board) return;
    const io = new IntersectionObserver(
      (entries) => {
        if (entries.some((e) => e.isIntersecting) && !isFetchingNextPage) void fetchNextPage();
      },
      { rootMargin: '400px' },
    );
    io.observe(el);
    return () => io.disconnect();
  }, [hasNextPage, isFetchingNextPage, fetchNextPage, board, flat.length]);
  const pages = q.data?.pages.length ?? 0;
  useEffect(() => {
    if (board && hasNextPage && !isFetchingNextPage && pages < 20) void fetchNextPage();
  }, [board, hasNextPage, isFetchingNextPage, fetchNextPage, pages]);

  const move = (delta: number) => {
    if (!flat.length) return;
    const i = flat.findIndex((x) => x.id === focusedId);
    const next =
      flat[Math.min(flat.length - 1, Math.max(0, i < 0 ? (delta > 0 ? 0 : flat.length - 1) : i + delta))]!;
    setFocusedId(next.id);
    document.querySelector(`[data-issue-id="${next.id}"]`)?.scrollIntoView?.({ block: 'nearest' });
  };
  const toggle = useCallback(
    (id: string) =>
      setSelected((s) => {
        const n = new Set(s);
        if (n.has(id)) n.delete(id);
        else n.add(id);
        return n;
      }),
    [],
  );
  const toggleColumn = useCallback(
    (ids: string[], on: boolean) =>
      setSelected((s) => {
        const n = new Set(s);
        for (const id of ids) {
          if (on) n.add(id);
          else n.delete(id);
        }
        return n;
      }),
    [],
  );
  const targets: Issue[] = useMemo(() => {
    if (selected.size) return flat.filter((i) => selected.has(i.id));
    const f = flat.find((i) => i.id === focusedId);
    return f ? [f] : [];
  }, [flat, selected, focusedId]);
  const openQuick = (k: Exclude<Quick, null>) => {
    if (targets.length) setQuick(k);
  };
  // LAUN-292: subscribe or unsubscribe the selected issues (Shift+S, Shift+U), or the focused one.
  const toast = useToast();
  const bulkSub = useBulkSubscription();
  // LAUN-256: move the selected issues to another team.
  const teams = useTeams();
  const [moving, setMoving] = useState(false);
  const subscribeTargets = (subscribe: boolean) => {
    if (!targets.length || bulkSub.isPending) return;
    const ids = targets.map((t) => t.identifier);
    bulkSub.mutate(
      { identifiers: ids, subscribe },
      {
        onSuccess: (failed) => {
          const n = ids.length - failed;
          const what = `${subscribe ? 'Subscribed to' : 'Unsubscribed from'} ${n} ${n === 1 ? 'issue' : 'issues'}`;
          if (failed) toast.show(`${what}. ${failed} could not be changed.`, { kind: 'error' });
          else toast.show(`${what}.`);
        },
        onError: () => toast.show('Could not change the subscriptions. Try again.', { kind: 'error' }),
      },
    );
  };

  useHotkeys({
    j: () => move(1),
    k: () => move(-1),
    Enter: () => {
      const f = flat.find((i) => i.id === focusedId);
      if (f) nav(`/${org}/issue/${f.identifier}`, { state: { issue: f } });
    },
    x: () => focusedId && toggle(focusedId),
    s: () => openQuick('status'),
    a: () => openQuick('assignee'),
    l: () => openQuick('label'),
    p: () => openQuick('priority'),
    S: () => subscribeTargets(true),
    U: () => subscribeTargets(false),
    Escape: () => {
      setSelected(new Set());
      setSelectMode(false);
    },
  });

  // LAUN-111: drag a list row by its handle (sort Manual only), or move it with Up / Down on the handle.
  const listRef = useRef<HTMLDivElement>(null);
  const [live, setLive] = useState('');
  const listDragOn = !board && kind === 'state' && manualOn && !focus && !extraKind; // focus groups are not columns: no reorder
  const latestGroups = useRef(groups);
  latestGroups.current = groups;
  const refocus = useRef<string | null>(null);
  const refocusTimer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  const listDrag = useListDrag({
    getList: () => listRef.current,
    getScroller: () => scrollRef.current,
    onDrop: (r) => {
      // LAUN-131: say "moved" only after the move is known to have happened. `place` answers false when it
      // refused (the team lacks the state) or the update failed and was rolled back.
      void actions
        .place(r.issue, r.column, r.placement)
        .then((ok) =>
          setLive(
            !ok
              ? `${r.issue.identifier} could not be moved`
              : r.issue.state.name === r.column
                ? `${r.issue.identifier} moved to position ${r.index + 1} of ${r.count} in ${r.column}`
                : `${r.issue.identifier} moved to ${r.column}, position ${r.index + 1} of ${r.count}`,
          ),
        );
    },
    announce: setLive,
  });
  const onHandlePress = useCallback(
    (e: ReactPointerEvent<HTMLElement>, issue: Issue) => listDrag.press(e, issue),
    [listDrag],
  );
  const placeIssue = actions.place;
  const placeRef = useRef(placeIssue);
  placeRef.current = placeIssue;
  // LAUN-131: `latestGroups` changes only after a render, so a second key press before it would compute from
  // the old order. While moves are in flight the order of each group is kept HERE, updated at once.
  const keyOrder = useRef(new Map<string, { id: string; teamId: string }[]>());
  const keyPending = useRef(0);
  const onHandleKey = useCallback((e: ReactKeyboardEvent<HTMLElement>, issue: Issue) => {
    if ((e.key !== 'ArrowUp' && e.key !== 'ArrowDown') || e.metaKey || e.ctrlKey || e.altKey || e.shiftKey)
      return;
    e.preventDefault();
    e.stopPropagation();
    const g = latestGroups.current.find((x) => x.name === issue.state.name);
    if (!g) return;
    const rows = keyOrder.current.get(g.name) ?? g.issues.map((i) => ({ id: i.id, teamId: i.team.id }));
    const step = stepPlacement(rows, issue.id, e.key === 'ArrowUp' ? -1 : 1);
    if (!step) {
      setLive(`${issue.identifier} cannot move further among the loaded issues`);
      return;
    }
    const rest = rows.filter((r) => r.id !== issue.id);
    const me = rows.find((r) => r.id === issue.id)!;
    keyOrder.current.set(g.name, [...rest.slice(0, step.index), me, ...rest.slice(step.index)]);
    keyPending.current += 1;
    refocus.current = issue.id;
    clearTimeout(refocusTimer.current);
    refocusTimer.current = setTimeout(() => (refocus.current = null), 800); // the update has rendered by then
    void placeRef.current(issue, g.name, step.placement).then((ok) => {
      keyPending.current -= 1;
      if (!ok || keyPending.current === 0) keyOrder.current.clear();
      setLive(
        ok
          ? `${issue.identifier} moved to position ${step.index + 1} of ${rows.length} in ${g.name}`
          : `${issue.identifier} could not be moved`,
      );
    });
  }, []);
  // The row moves in the DOM (or is drawn again): keep the keyboard on its handle, unless the person has
  // since moved on (focus is on something else).
  useLayoutEffect(() => {
    const id = refocus.current;
    if (!id) return;
    const a = document.activeElement;
    if (a && a !== document.body) return; // still on the handle, or the person went elsewhere
    const h = listRef.current?.querySelector<HTMLElement>(`[data-issue-id="${id}"] [data-drag-handle]`);
    if (h && document.activeElement !== h) h.focus();
  });
  // The data changed under a drag, or the drop's own update has rendered.
  useLayoutEffect(() => listDrag.rowsChanged(), [listDrag, groups]);

  const filtered = activeFilterCount(filters) > 0;

  // With a title the count sits in the head row. Without one (the cycle page) it floats, so the bar and the rows do not move.
  const selCount = selecting ? (
    <span className={styles.selCount} role="status">
      {selected.size} selected
      <button
        type="button"
        className={`${ui.btn} ${ui.ghost}`}
        aria-disabled={bulkSub.isPending || undefined}
        title="Shift+S"
        onClick={() => subscribeTargets(true)}
      >
        Subscribe
      </button>
      <button
        type="button"
        className={`${ui.btn} ${ui.ghost}`}
        aria-disabled={bulkSub.isPending || undefined}
        title="Shift+U"
        onClick={() => subscribeTargets(false)}
      >
        Unsubscribe
      </button>
      {(teams.data?.length ?? 0) > 1 && (
        <button
          type="button"
          className={`${ui.btn} ${ui.ghost}`}
          disabled={selected.size === 0}
          onClick={() => setMoving(true)}
        >
          Move to team
        </button>
      )}
      <button
        type="button"
        className={`${ui.btn} ${ui.ghost}`}
        onClick={() => {
          setSelected(new Set());
          setSelectMode(false);
        }}
      >
        Clear
      </button>
    </span>
  ) : null;

  // "Show all columns" clears the choices of the group kind on screen only (LAUN-171: each kind keeps its own).
  const showAllColumns = () =>
    onColumnsChange?.({
      ...columns,
      hideEmpty: false,
      hidden: columns.hidden.filter((n) => !entriesOf(kind, columns.hidden).includes(n)),
    });
  // LAUN-171: a drop on an assignee or priority column sets that value (one update per card).
  const dropValue = (held: Issue[], col: Group, priority?: number) => {
    setSelected(new Set()); // the selection is spent by a drop
    let fields: Parameters<typeof actions.setFields>[1];
    if (kind === 'assignee') {
      const m = col.value === null ? null : members.data?.find((x) => x.username === col.value);
      if (m === undefined) return; // not an active member: nothing to set
      fields = { assignee: m, priority };
    } else fields = { priority: Number(col.value) };
    void Promise.all(held.map((i) => actions.setFields(i, fields)));
  };
  const dragOn =
    !extraKind && kind !== 'label' && kind !== 'delegate' && kind !== 'project' && kind !== 'milestone';
  const notManual = !manualOn;
  const renderBoard = (cols: Group[], laneOf?: Group) => (
    <BoardView
      columns={cols}
      org={org}
      focusedId={focusedId}
      selected={selected}
      selecting={selecting}
      onFocus={setFocusedId}
      onToggle={toggle}
      onDrop={(issue, column, placement, priority) => void actions.place(issue, column, placement, priority)}
      onToggleColumn={toggleColumn}
      onDropGroup={(issues, column, base, stateOnly, priority) => {
        // The selection is spent by a drop. With lanes only the cards that moved leave it: the selection of the
        // other lanes stays (a drag holds the selected cards of the dragged card's lane only).
        setSelected((s) => spendSelection(s, issues, !!laneKind));
        void actions.placeMany(issues, column, base, stateOnly, priority);
      }}
      kind={kind}
      dragOn={dragOn}
      sortName={notManual && dragOn && !laneKind ? sortLabel : undefined}
      priorityDrop={dragOn && notManual && (kind === 'state' || kind === 'assignee')}
      show={display.cardProps}
      cycles={lookups.cycles}
      lane={!!laneKind}
      scrollKey={laneOf && laneKind ? laneId(laneKind, laneOf.key) : undefined}
      boardLabel={laneOf ? `${laneOf.name} board` : undefined}
      onDropValue={dropValue}
      loadingMore={hasNextPage}
      reorder={manualOn && kind === 'state' && !laneKind}
      onCreate={
        kind !== 'state' || extraKind || laneKind
          ? undefined
          : (state) =>
              openCreate({
                state,
                team: lockTeam ?? filters.team,
                ...(scopeTeams?.length ? { firstTeams: scopeTeams } : {}),
              })
      }
    />
  );
  const boardShown = board && !blocked && !q.isPending && !q.isError;

  return (
    <div className={`${styles.page} ${selecting ? styles.selecting : ''}`}>
      {title && (
        <div className={styles.pageHead}>
          {title}
          {selCount}
        </div>
      )}
      {tabs}
      <FilterBar
        filters={filters}
        onChange={setFilters}
        onResetView={onResetView}
        onSaveAsView={canSaveView ? () => setSavingView(true) : undefined}
        columnsControl={
          board && onColumnsChange && !extraKind ? (
            <ColumnsControl all={groups} prefs={columns} onChange={onColumnsChange} kind={kind} />
          ) : undefined
        }
        groupLocked={extraKind !== undefined}
        displayControl={
          onDisplayChange ? (
            <DisplayControl
              value={display}
              onChange={onDisplayChange}
              board={board}
              manual={filters.sort === 'manual'}
            />
          ) : undefined
        }
        lockAssignee={lockAssignee}
        lockTeam={lockTeam}
        lockProduct={lockProduct}
        lockProject={lockProject}
        milestoneProject={milestoneProject}
        scopeTeams={scopeTeams}
        selectMode={selecting}
        onSelectMode={(on) => {
          setSelectMode(on);
          if (!on) setSelected(new Set());
        }}
      />
      <div
        ref={scrollRef}
        className={`${styles.scroll} ${boardShown ? styles.scrollBoard : ''}`}
        data-testid="issues-scroll"
      >
        {blocked ? (
          blocked
        ) : q.isPending || (focus === null && !board) ? (
          <SkeletonRows />
        ) : q.isError ? (
          <ErrorState error={q.error} onRetry={() => void q.refetch()} title="Could not load issues" />
        ) : flat.length === 0 && !board ? (
          <EmptyState title={filtered ? 'No issues match these filters' : emptyTitle}>
            {filtered ? (
              <button
                type="button"
                className={ui.btn}
                onClick={() =>
                  setFilters({
                    ...filters,
                    state: [],
                    label: [],
                    priority: undefined,
                    q: '',
                    assignee: undefined,
                    project: undefined,
                    milestone: undefined,
                  })
                }
              >
                Clear filters
              </button>
            ) : (
              emptyNone
            )}
          </EmptyState>
        ) : board ? (
          <>
            <div className={styles.boardHint} data-testid="board-hint">
              {hiddenColumns > 0 && boardShownColumns.length > 0 && onColumnsChange && (
                <span className={styles.boardHidden} data-testid="board-hidden">
                  {hiddenColumns} {hiddenColumns === 1 ? 'column' : 'columns'} hidden, holding {hiddenIssues}{' '}
                  {hiddenIssues === 1 ? 'issue' : 'issues'}.
                  <button type="button" className={`${ui.btn} ${ui.ghost}`} onClick={showAllColumns}>
                    Show all columns
                  </button>
                </span>
              )}
              {extraKind ? (
                <span data-testid="drag-off-hint">
                  Grouped by {EXTRA_GROUP_NAMES[extraKind].toLowerCase()} (Display). Dragging is off for this
                  grouping.
                  <button type="button" className={`${ui.btn} ${ui.ghost}`} onClick={groupDefault}>
                    Group by: Default
                  </button>
                </span>
              ) : kind === 'label' || kind === 'delegate' || kind === 'project' || kind === 'milestone' ? (
                <span data-testid="drag-off-hint">
                  {kind === 'label'
                    ? 'Dragging is off when the board is grouped by label: a card can have several labels. A card with several shows under its first. Open a card to change its labels.'
                    : kind === 'delegate'
                      ? 'Dragging is off when the board is grouped by delegate. Open a card to change its delegate.'
                      : kind === 'project'
                        ? 'Dragging is off when the board is grouped by project: changing a project is not a quick move. Open a card to change its project.'
                        : 'Dragging is off when the board is grouped by milestone. Open a card to change its milestone.'}
                </span>
              ) : kind !== 'state' ? (
                <>
                  {notManual && `Sort is ${sortLabel}. `}
                  {kind === 'assignee'
                    ? 'Drag a card to another column to change its assignee; "Unassigned" clears it.'
                    : 'Drag a card to another column to change its priority.'}
                  {' The order inside a column is not saved.'}
                </>
              ) : laneKind ? (
                `Swimlanes by ${LANE_NAMES[laneKind].toLowerCase()} (Display). Drag a card to another column in its swimlane to change its status; the order inside a column is not saved.`
              ) : filters.sort === 'manual' ? (
                'Drag a card to change its place. The order is saved.'
              ) : (
                <>
                  Sort is {sortLabel}. Drag a card to another column to change its status; switch to Manual to
                  reorder inside a column.
                  <button type="button" className={`${ui.btn} ${ui.ghost}`} onClick={backToManual}>
                    Switch to Manual
                  </button>
                </>
              )}
            </div>
            {boardShownColumns.length === 0 ? (
              <EmptyState title={filtered ? 'No columns to show for these filters' : 'No columns to show'}>
                {onColumnsChange && (
                  <button type="button" className={ui.btn} onClick={showAllColumns}>
                    Show all columns
                  </button>
                )}
              </EmptyState>
            ) : laneKind ? (
              <Swimlanes
                lanes={laneList}
                kind={laneKind}
                closed={closedLanes}
                onToggle={toggleLane}
                columns={boardShownColumns}
                label={LANE_NAMES[laneKind]}
                render={(cols, lane) => renderBoard(cols, lane)}
              />
            ) : (
              renderBoard(boardShownColumns)
            )}
          </>
        ) : (
          <>
            <div className={styles.boardHint} data-testid="list-hint">
              {extraKind ? (
                <>
                  Grouped by {EXTRA_GROUP_NAMES[extraKind].toLowerCase()} (Display). Dragging is off for this
                  grouping.
                  <button type="button" className={`${ui.btn} ${ui.ghost}`} onClick={groupDefault}>
                    Group by: Default
                  </button>
                </>
              ) : focus ? (
                'Grouped in focus order: urgent, blocked, current cycle, active, triage, backlog, done.'
              ) : kind === 'milestone' ? (
                'Grouped by milestone. Switch the group to Status to reorder.'
              ) : listDragOn ? (
                'Drag the handle at the left of a row to change its place. The order is saved.'
              ) : (
                <>
                  Sort is {sortLabel}: switch to Manual to reorder.
                  <button type="button" className={`${ui.btn} ${ui.ghost}`} onClick={backToManual}>
                    Switch to Manual
                  </button>
                </>
              )}
            </div>
            <div ref={listRef} className={styles.listWrap} data-list="">
              {groups.map((g) => (
                <section key={g.key} aria-label={g.name} className={styles.group} data-group={g.name}>
                  <h2 className={styles.groupHead}>
                    {!g.plain && <StatusIcon type={g.type} color={g.color} name={g.name} />} {g.name}{' '}
                    <span className={styles.count}>{g.issues.length}</span>
                    <Points issues={g.issues} partial={!!more} />
                  </h2>
                  <ul className={styles.list}>
                    {g.issues.map((i) => (
                      <IssueRow
                        key={i.id}
                        issue={i}
                        org={org}
                        focused={focusedId === i.id}
                        selected={selected.has(i.id)}
                        selecting={selecting}
                        onFocus={setFocusedId}
                        onToggle={toggle}
                        onHandlePress={listDragOn ? onHandlePress : undefined}
                        onHandleKey={listDragOn ? onHandleKey : undefined}
                        show={display.rowProps}
                        cycles={lookups.cycles}
                      />
                    ))}
                  </ul>
                </section>
              ))}
            </div>
            <div className="sr-only" aria-live="polite" data-testid="list-live">
              {live}
            </div>
            <div ref={sentinel} className={styles.sentinel}>
              {isFetchingNextPage ? (
                <Spinner label="Loading more" />
              ) : hasNextPage ? (
                <button type="button" className={ui.btn} onClick={() => void fetchNextPage()}>
                  Load more
                </button>
              ) : (
                <span className={ui.hint}>{flat.length} issues</span>
              )}
            </div>
          </>
        )}
      </div>

      {!title && selCount && <div className={styles.selFloat}>{selCount}</div>}
      {quick && (
        <QuickPicker kind={quick} targets={targets} actions={actions} onClose={() => setQuick(null)} />
      )}
      {moving && targets.length > 0 && (
        <MoveIssueDialog
          issues={targets}
          onClose={() => setMoving(false)}
          onDone={() => {
            setSelected(new Set());
            setSelectMode(false);
          }}
        />
      )}
      {savingView && (
        <SaveViewDialog
          mode="create"
          onSubmit={(v) =>
            createView.mutateAsync({
              name: v.name,
              description: v.description,
              scope: v.scope,
              config: toConfig(filters, columns, v.scope, display),
            })
          }
          onClose={(saved) => {
            setSavingView(false);
            if (saved) nav(`/${org}/views/${saved.id}`);
          }}
        />
      )}
    </div>
  );
}
