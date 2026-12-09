import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { Link } from 'react-router-dom';
import { useMyPreferences, useMyPrefs } from '../../api/queries';
import { ApiError, errorMessage, isConflict } from '../../api/errors';
import type { Cycle, Project } from '../../api/types';
import { PriorityIcon } from '../../ui/Icons';
import { Logo } from '../../ui/Logo';
import { useToast } from '../../ui/Toast';
import { priorityLabel } from '../../lib/priority';
import { ProjectStatusBadge } from './ProjectStatusIcon';
import { formatDay, isOverdue } from './projects';
import { HEALTH_LABEL, healthOf, projectPriority } from './projectsView';
import {
  barLabel,
  barOf,
  cycleBands,
  datePatch,
  groupRows,
  type GroupOptions,
  isViolated,
  moveDates,
  PX_PER_DAY,
  rangeOf,
  sameDates,
  ticksOf,
  widthOf,
  xOf,
  ZOOM_LABEL,
  type DependencyEdge,
  type Dates,
  type Edge,
  type TlGroup,
  type TlProp,
  type Zoom,
} from './timeline';
import { useMoveProjectDates, type Milestone } from './queries';
import { useUpdateMilestone } from './queries';
import { addDays } from './projectsView';
import base from './projects.module.css';
import styles from './timeline.module.css';

export const ROW_H = 40;
export const GROUP_H = 28;
/** The left column: narrower on a phone (decisions-T92 #20). */
const leftWidth = (): number => (typeof window !== 'undefined' && window.innerWidth <= 640 ? 140 : 260);
const HANDLE = 8;

interface Draft {
  id: string;
  from: Dates;
  dates: Dates;
}

const datesOf = (p: Project): Dates => ({ startDate: p.startDate, targetDate: p.targetDate });

/**
 * LAUN-301 (decisions-T92): the projects as bars on a date axis. `projects` are the rows to draw (the page filters them);
 * `milestones` and `cycles` are optional layers; `dependencies` is optional and, until the project dependency data
 * exists (T92 #10), the page passes none. `today` comes from the caller so tests fix the clock.
 */
export function ProjectTimeline(props: TimelineProps) {
  // LAUN-403: the axis starts on the person's first day of the week, so it is drawn only once the preference is
  // known (a failed read counts as known: the default applies). This avoids a one-time shift of the axis.
  const prefs = useMyPreferences();
  if (prefs.isPending) return null;
  return <TimelineBody {...props} />;
}

interface TimelineProps {
  projects: Project[];
  milestones: Milestone[];
  cycles: Cycle[];
  dependencies?: DependencyEdge[];
  /** Group options (LAUN-369): the org's status order and each project's initiatives. */
  groupOptions?: GroupOptions;
  org: string;
  today: string;
  zoom: Zoom;
  group: TlGroup;
  show: Set<TlProp>;
  readOnly?: boolean;
}

function TimelineBody({
  projects,
  milestones,
  cycles,
  dependencies,
  groupOptions,
  org,
  today,
  zoom,
  group,
  show,
  readOnly = false,
}: TimelineProps) {
  const toast = useToast();
  const move = useMoveProjectDates();
  const scrollRef = useRef<HTMLDivElement>(null);
  const [draft, setDraft] = useState<Draft | null>(null);
  const [pending, setPending] = useState<Record<string, Dates>>({});
  const [live, setLive] = useState('');
  // LAUN-370: milestone drag. `msDraft` is the unsaved move, `msPending` the dates being saved (the route has no version).
  const updateMilestone = useUpdateMilestone();
  const [msDraft, setMsDraft] = useState<{ id: string; from: string; date: string } | null>(null);
  const [msFocus, setMsFocus] = useState<Record<string, string>>({});
  const [msPending, setMsPending] = useState<Record<string, string>>({});
  const msInflight = useRef<Set<string>>(new Set());
  // Latest saved version per project and the saves in flight: read synchronously, never from a render closure (T92 #14).
  const versions = useRef<Record<string, number>>({});
  const inflight = useRef<Set<string>>(new Set());
  const stopDrag = useRef<(() => void) | null>(null);
  // A drag listener must not outlive the page.
  useEffect(() => () => stopDrag.current?.(), []);
  const px = PX_PER_DAY[zoom];
  const LEFT_W = leftWidth();

  const datesFor = useCallback(
    (p: Project): Dates => (draft?.id === p.id ? draft.dates : (pending[p.id] ?? datesOf(p))),
    [draft, pending],
  );

  const byProject = useMemo(() => {
    const m = new Map<string, Milestone[]>();
    const ids = new Set(projects.map((p) => p.id));
    for (const ms of milestones) {
      if (ms.archivedAt || !ms.targetDate || !ids.has(ms.projectId)) continue;
      m.set(ms.projectId, [...(m.get(ms.projectId) ?? []), ms]);
    }
    for (const l of m.values())
      l.sort((a, b) => a.targetDate!.localeCompare(b.targetDate!) || a.id.localeCompare(b.id));
    return m;
  }, [milestones, projects]);
  const firstDay = useMyPrefs().firstDayOfWeek;
  const bands = useMemo(() => cycleBands(cycles), [cycles]);

  const range = useMemo(() => {
    const days: string[] = [];
    for (const p of projects) {
      if (p.startDate) days.push(p.startDate);
      if (p.targetDate) days.push(p.targetDate);
    }
    if (show.has('milestones'))
      for (const l of byProject.values()) for (const m of l) days.push(m.targetDate!);
    for (const b of bands) days.push(b.from, b.to);
    return rangeOf(days, today, zoom, firstDay);
    // Dates of a drag are left out on purpose: the axis must not move under the pointer.
  }, [projects, byProject, bands, show, today, zoom, firstDay]);
  const totalW = range.days * px;
  const ticks = useMemo(() => ticksOf(range, zoom, firstDay), [range, zoom, firstDay]);

  const groups = useMemo(() => groupRows(projects, group, groupOptions), [projects, group, groupOptions]);
  // Row layout: every row has a fixed height, so a line can find its bars without measuring.
  const layout = useMemo(() => {
    const rows = new Map<string, number>();
    const heads: { id: string; name: string; y: number; count: number }[] = [];
    let y = 0;
    for (const g of groups) {
      if (group !== 'none') {
        heads.push({ id: g.id, name: g.name, y, count: g.projects.length });
        y += GROUP_H;
      }
      for (const p of g.projects) {
        rows.set(p.id, y);
        y += ROW_H;
      }
    }
    return { rows, heads, height: y };
  }, [groups, group]);

  // Open at today, again when the zoom changes.
  useEffect(() => {
    const el = scrollRef.current;
    if (el) el.scrollLeft = Math.max(0, xOf(range, today, zoom) - 120);
    // Only on a zoom change or a new axis start: not on every refetch.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [zoom, range.from]);

  const save = useCallback(
    async (p: Project, from: Dates, to: Dates) => {
      const patch = datePatch(from, to);
      if (Object.keys(patch).length === 0 || inflight.current.has(p.id)) return;
      inflight.current.add(p.id);
      setPending((c) => ({ ...c, [p.id]: to }));
      try {
        const saved = await move.mutateAsync({
          id: p.id,
          version: Math.max(p.version, versions.current[p.id] ?? 0),
          patch,
        });
        versions.current[p.id] = saved.version;
        setLive(`${p.name} moved to ${summary(to)}.`);
        toast.show(`Moved ${p.name} to ${summary(to)}.`, {
          ms: 10_000,
          action: (
            <button
              type="button"
              className={styles.undo}
              onClick={() => {
                if (inflight.current.has(p.id)) return;
                inflight.current.add(p.id);
                void move
                  .mutateAsync({
                    id: p.id,
                    version: versions.current[p.id] ?? saved.version,
                    patch: datePatch(to, from),
                  })
                  .then((undone) => {
                    versions.current[p.id] = undone.version;
                    setLive(`Undone: ${p.name} is back to ${summary(from)}.`);
                  })
                  .catch((e: unknown) => toast.show(refusal(e), { kind: 'error' }))
                  .finally(() => inflight.current.delete(p.id));
              }}
            >
              Undo
            </button>
          ),
        });
      } catch (e) {
        setLive(`${p.name} could not be moved.`);
        toast.show(refusal(e), { kind: 'error' });
      } finally {
        inflight.current.delete(p.id);
        setPending((c) => {
          const { [p.id]: _gone, ...rest } = c;
          return rest;
        });
      }
    },
    [move, toast],
  );

  // ---- pointer drag ----
  const startDrag = (e: React.PointerEvent, p: Project, edge: Edge) => {
    if (readOnly || e.button !== 0 || inflight.current.has(p.id)) return;
    e.preventDefault();
    stopDrag.current?.();
    const from = pending[p.id] ?? datesOf(p);
    const x0 = e.clientX;
    let latest = from;
    const onMove = (ev: PointerEvent) => {
      const next = moveDates(from, edge, Math.round((ev.clientX - x0) / px));
      if (sameDates(next, latest) && latest !== from) return; // same day: no render
      latest = next;
      setDraft({ id: p.id, from, dates: latest });
    };
    const end = () => {
      stopDrag.current = null;
      window.removeEventListener('pointermove', onMove);
      window.removeEventListener('pointerup', onUp);
      window.removeEventListener('pointercancel', onCancel);
      window.removeEventListener('keydown', onKey);
    };
    const onUp = () => {
      end();
      setDraft(null);
      if (!sameDates(from, latest)) void save(p, from, latest);
    };
    const onCancel = () => {
      end();
      setDraft(null);
    };
    const onKey = (ev: KeyboardEvent) => {
      if (ev.key === 'Escape') {
        onCancel();
        setLive(`Move of ${p.name} canceled.`);
      }
    };
    window.addEventListener('pointermove', onMove);
    window.addEventListener('pointerup', onUp);
    window.addEventListener('pointercancel', onCancel);
    window.addEventListener('keydown', onKey);
    stopDrag.current = end;
  };

  // ---- keyboard ----
  const onBarKey = (e: React.KeyboardEvent, p: Project) => {
    if (readOnly || inflight.current.has(p.id)) return;
    const arrow = e.key === 'ArrowLeft' ? -1 : e.key === 'ArrowRight' ? 1 : 0;
    if (arrow) {
      e.preventDefault();
      const edge: Edge = e.altKey ? (e.ctrlKey ? 'start' : 'target') : 'both';
      const from = draft?.id === p.id ? draft.from : (pending[p.id] ?? datesOf(p));
      const cur = draft?.id === p.id ? draft.dates : from;
      const next = moveDates(cur, edge, arrow * (e.shiftKey ? 7 : 1));
      setDraft({ id: p.id, from, dates: next });
      setLive(`${p.name}: ${summary(next)}. Press Enter to save, Escape to cancel.`);
    } else if (e.key === 'Enter' && draft?.id === p.id) {
      e.preventDefault();
      commitKey(p);
    } else if (e.key === 'Escape' && draft?.id === p.id) {
      e.preventDefault();
      setDraft(null);
      setLive(`Move of ${p.name} canceled.`);
    }
  };
  // Leaving the bar cancels an unsaved keyboard edit, as the live region says (T92 #13).
  const cancelKey = (p: Project) => {
    if (!draft || draft.id !== p.id) return;
    setDraft(null);
    setLive(`Move of ${p.name} canceled.`);
  };
  const commitKey = (p: Project) => {
    if (!draft || draft.id !== p.id) return;
    const d = draft;
    setDraft(null);
    if (!sameDates(d.from, d.dates)) void save(p, d.from, d.dates);
  };

  // ---- milestone drag (LAUN-370) ----
  const msDate = (m: Milestone): string =>
    msDraft?.id === m.id ? msDraft.date : (msPending[m.id] ?? m.targetDate!);
  // A counter per milestone: an Undo toast belongs to ONE move and is dropped when a newer one exists (decisions-T139 #4).
  const msSeq = useRef<Record<string, number>>({});
  const runMs = async (m: Milestone, to: string) => {
    msInflight.current.add(m.id);
    setMsPending((c) => ({ ...c, [m.id]: to }));
    try {
      await updateMilestone.mutateAsync({ id: m.id, body: { targetDate: to } });
    } finally {
      msInflight.current.delete(m.id);
      setMsPending((c) => {
        const { [m.id]: _gone, ...rest } = c;
        return rest;
      });
    }
  };
  const saveMilestone = async (m: Milestone, from: string, to: string) => {
    if (from === to) return;
    if (msInflight.current.has(m.id)) {
      toast.show(`Milestone ${m.name} is still saving. Try again in a moment.`);
      return;
    }
    const seq = (msSeq.current[m.id] = (msSeq.current[m.id] ?? 0) + 1);
    try {
      await runMs(m, to);
      setLive(`Milestone ${m.name} moved to ${formatDay(to)}.`);
      toast.show(`Moved milestone ${m.name} to ${formatDay(to)}.`, {
        ms: 10_000,
        action: (
          <button
            type="button"
            className={styles.undo}
            onClick={() => {
              if (msInflight.current.has(m.id)) {
                toast.show(`Milestone ${m.name} is still saving. Try again in a moment.`);
                return;
              }
              if (msSeq.current[m.id] !== seq) {
                toast.show(`Milestone ${m.name} was moved again, so this Undo was skipped.`);
                return;
              }
              msSeq.current[m.id] = seq + 1;
              void runMs(m, from)
                .then(() => setLive(`Undone: milestone ${m.name} is back on ${formatDay(from)}.`))
                .catch((e: unknown) => toast.show(milestoneRefusal(e), { kind: 'error' }));
            }}
          >
            Undo
          </button>
        ),
      });
    } catch (e) {
      setLive(`Milestone ${m.name} could not be moved.`);
      toast.show(milestoneRefusal(e), { kind: 'error' });
    }
  };
  const startMsDrag = (e: React.PointerEvent, m: Milestone) => {
    if (readOnly || e.button !== 0 || msInflight.current.has(m.id)) return;
    e.preventDefault();
    e.stopPropagation();
    stopDrag.current?.();
    const from = msPending[m.id] ?? m.targetDate!;
    const x0 = e.clientX;
    let latest = from;
    const end = () => {
      stopDrag.current = null;
      window.removeEventListener('pointermove', onMove);
      window.removeEventListener('pointerup', onUp);
      window.removeEventListener('pointercancel', onCancel);
      window.removeEventListener('keydown', onKey);
    };
    const onMove = (ev: PointerEvent) => {
      const next = addDays(from, Math.round((ev.clientX - x0) / px));
      if (next === latest) return;
      latest = next;
      setMsDraft({ id: m.id, from, date: next });
    };
    const onUp = () => {
      end();
      setMsDraft(null);
      if (latest !== from) void saveMilestone(m, from, latest);
    };
    const onCancel = () => {
      end();
      setMsDraft(null);
    };
    const onKey = (ev: KeyboardEvent) => {
      if (ev.key === 'Escape') {
        onCancel();
        setLive(`Move of milestone ${m.name} canceled.`);
      }
    };
    window.addEventListener('pointermove', onMove);
    window.addEventListener('pointerup', onUp);
    window.addEventListener('pointercancel', onCancel);
    window.addEventListener('keydown', onKey);
    stopDrag.current = end;
  };
  const onMsKey = (e: React.KeyboardEvent, m: Milestone) => {
    if ((e.key === 'ArrowUp' || e.key === 'ArrowDown') && !msDraft) {
      // Roving focus: one tab stop per row, Up and Down walk the row's markers (decisions-T139 #5).
      const all = [
        ...(e.currentTarget.parentElement?.querySelectorAll<HTMLElement>('[data-milestone]') ?? []),
      ];
      const next = all[all.indexOf(e.currentTarget as HTMLElement) + (e.key === 'ArrowDown' ? 1 : -1)];
      if (next) {
        e.preventDefault();
        next.focus();
      }
      return;
    }
    if (readOnly || msInflight.current.has(m.id)) return;
    const arrow = e.key === 'ArrowLeft' ? -1 : e.key === 'ArrowRight' ? 1 : 0;
    if (arrow) {
      e.preventDefault();
      const from = msDraft?.id === m.id ? msDraft.from : (msPending[m.id] ?? m.targetDate!);
      const cur = msDraft?.id === m.id ? msDraft.date : from;
      const next = addDays(cur, arrow * (e.shiftKey ? 7 : 1));
      setMsDraft({ id: m.id, from, date: next });
      setLive(`Milestone ${m.name}: ${formatDay(next)}. Press Enter to save, Escape to cancel.`);
    } else if (e.key === 'Enter' && msDraft?.id === m.id) {
      e.preventDefault();
      const d = msDraft;
      setMsDraft(null);
      void saveMilestone(m, d.from, d.date);
    } else if (e.key === 'Escape' && msDraft?.id === m.id) {
      e.preventDefault();
      setMsDraft(null);
      setLive(`Move of milestone ${m.name} canceled.`);
    }
  };

  // ---- lines ----
  const lines = useMemo(() => {
    if (!dependencies || !show.has('dependencies')) return [];
    const byId = new Map(projects.map((p) => [p.id, p]));
    const out: { key: string; d: string; violated: boolean }[] = [];
    for (const e of dependencies) {
      const a = byId.get(e.blockerId);
      const b = byId.get(e.blockedId);
      if (!a || !b) continue;
      const da = datesFor(a);
      const db = datesFor(b);
      const ba = barOf(a, da);
      const bb = barOf(b, db);
      const ya = layout.rows.get(a.id);
      const yb = layout.rows.get(b.id);
      if (!ba || !bb || ya === undefined || yb === undefined) continue;
      const x1 = xOf(range, ba.end, zoom) + widthOf(ba.end, ba.end, zoom);
      const x2 = xOf(range, bb.start, zoom);
      const y1 = ya + ROW_H / 2;
      const y2 = yb + ROW_H / 2;
      const mid = Math.max(x1 + 8, Math.min(x2 - 8, (x1 + x2) / 2));
      out.push({
        key: `${e.blockerId}>${e.blockedId}`,
        d: `M${x1},${y1} H${mid} V${y2} H${x2}`,
        violated: isViolated(
          { state: a.state, targetDate: da.targetDate },
          { state: b.state, startDate: db.startDate },
        ),
      });
    }
    return out;
  }, [dependencies, show, projects, datesFor, layout, range, zoom]);

  const byId = useMemo(() => new Map(projects.map((x) => [x.id, x])), [projects]);
  const showFacts = show.has('lead') || show.has('priority') || show.has('status') || show.has('health');
  const todayX = xOf(range, today, zoom) + px / 2;
  const fmt = formatDay;
  const headH = bands.length > 0 ? 48 : 28;

  const renderRow = (p: Project) => {
    const dates = datesFor(p);
    const bar = barOf(p, dates);
    const ms = show.has('milestones') ? (byProject.get(p.id) ?? []) : [];
    const h = healthOf({ state: p.state, targetDate: dates.targetDate }, today);
    const over = isOverdue({ state: p.state, targetDate: dates.targetDate }, today);
    const finished = p.state === 'completed' || p.state === 'canceled';
    const dragging = draft?.id === p.id;
    const barW = bar ? Math.max(widthOf(bar.start, bar.end, zoom), 6) : 0;
    // A short bar has no edge handles: they would cover the whole body (T92 #12).
    const handles = !readOnly && !!bar && bar.hasStart && bar.hasTarget && barW >= 24;
    return (
      <div key={p.id} className={styles.row} style={{ height: ROW_H, width: LEFT_W + totalW }}>
        <div className={styles.left} style={{ width: LEFT_W }}>
          <Link to={`/${org}/projects/${p.id}`} className={styles.name}>
            <Logo name={p.name} src={p.avatarUrl} emoji={p.emoji} size={18} decorative />
            <span className={styles.nameText}>{p.name}</span>
          </Link>
          {showFacts && (
            <span className={styles.facts}>
              {show.has('status') && <ProjectStatusBadge status={p.status} className={base.state} />}
              {show.has('health') && (
                <span className={`${base.health} ${base[`health_${h}`] ?? ''}`}>{HEALTH_LABEL[h]}</span>
              )}
              {show.has('priority') && projectPriority(p) > 0 && (
                <span className={styles.fact}>
                  <PriorityIcon priority={projectPriority(p)} />
                  {priorityLabel(projectPriority(p))}
                </span>
              )}
              {show.has('lead') && <span className={styles.fact}>{p.lead ? p.lead.name : 'No lead'}</span>}
            </span>
          )}
        </div>
        <div className={styles.track} style={{ width: totalW }}>
          {!bar && <span className={styles.noDates}>No dates</span>}
          {bar && (
            <div
              role="group"
              aria-roledescription="timeline bar"
              aria-label={barLabel(p, dates, today, fmt)}
              tabIndex={0}
              aria-describedby={readOnly ? undefined : 'tl-key-hint'}
              data-project={p.id}
              className={[
                styles.bar,
                !bar.hasStart || !bar.hasTarget ? styles.barOpen : '',
                finished ? styles.barDone : '',
                over ? styles.barOver : '',
                dragging ? styles.barDrag : '',
                readOnly ? styles.barRo : '',
              ].join(' ')}
              style={{
                left: xOf(range, bar.start, zoom),
                width: Math.max(widthOf(bar.start, bar.end, zoom), 6),
              }}
              onPointerDown={(e) => startDrag(e, p, 'both')}
              onKeyDown={(e) => onBarKey(e, p)}
              onBlur={() => cancelKey(p)}
              title={`${p.name}: ${summary(dates)}`}
            >
              {handles && (
                <span
                  className={`${styles.handle} ${styles.handleL}`}
                  style={{ width: HANDLE }}
                  data-edge="start"
                  aria-hidden="true"
                  onPointerDown={(e) => {
                    e.stopPropagation();
                    startDrag(e, p, 'start');
                  }}
                />
              )}
              <span className={styles.barText}>{p.name}</span>
              {handles && (
                <span
                  className={`${styles.handle} ${styles.handleR}`}
                  style={{ width: HANDLE }}
                  data-edge="target"
                  aria-hidden="true"
                  onPointerDown={(e) => {
                    e.stopPropagation();
                    startDrag(e, p, 'target');
                  }}
                />
              )}
            </div>
          )}
          {ms.map((m) => (
            <span
              key={m.id}
              className={`${styles.milestone} ${readOnly ? '' : styles.milestoneMove}`}
              role="button"
              aria-roledescription="milestone marker"
              aria-label={`Milestone ${m.name}, ${fmt(msDate(m))}`}
              aria-describedby={readOnly ? undefined : 'tl-ms-hint'}
              tabIndex={
                (ms.some((x) => x.id === msFocus[p.id]) ? msFocus[p.id] : ms[0]!.id) === m.id ? 0 : -1
              }
              onFocus={() => setMsFocus((c) => (c[p.id] === m.id ? c : { ...c, [p.id]: m.id }))}
              data-milestone={m.id}
              title={`${m.name}, ${fmt(msDate(m))}`}
              style={{ left: xOf(range, msDate(m), zoom) + px / 2 - 6 }}
              onPointerDown={(e) => startMsDrag(e, m)}
              onKeyDown={(e) => onMsKey(e, m)}
              onBlur={() => msDraft?.id === m.id && setMsDraft(null)}
            />
          ))}
        </div>
      </div>
    );
  };

  return (
    <div className={styles.wrap}>
      <div ref={scrollRef} className={styles.scroll} data-testid="timeline-scroll">
        <div className={styles.canvas} style={{ width: LEFT_W + totalW }}>
          <div className={styles.head} style={{ height: headH, width: LEFT_W + totalW }} aria-hidden="true">
            <div className={styles.headLeft} style={{ width: LEFT_W }}>
              {ZOOM_LABEL[zoom]} view
            </div>
            <div className={styles.axis} style={{ width: totalW }}>
              {bands.length > 0 &&
                bands.map((b) => (
                  <span
                    key={b.id}
                    className={styles.cycleTag}
                    style={{ left: xOf(range, b.from, zoom), width: widthOf(b.from, b.to, zoom) }}
                  >
                    {b.label}
                  </span>
                ))}
              {ticks.map((t) => (
                <span
                  key={t.day}
                  className={`${styles.tick} ${t.major ? styles.tickMajor : ''}`}
                  style={{ left: xOf(range, t.day, zoom), top: bands.length > 0 ? 20 : 0 }}
                >
                  {t.label}
                </span>
              ))}
            </div>
          </div>
          <div className={styles.body} style={{ height: layout.height, width: LEFT_W + totalW }}>
            <div className={styles.layer} style={{ left: LEFT_W, width: totalW }} aria-hidden="true">
              {bands.map((b, i) => (
                <div
                  key={b.id}
                  data-cycle={b.id}
                  className={`${styles.band} ${i % 2 ? styles.bandOdd : ''}`}
                  style={{ left: xOf(range, b.from, zoom), width: widthOf(b.from, b.to, zoom) }}
                />
              ))}
              <div className={styles.today} data-testid="timeline-today" style={{ left: todayX }} />
              {lines.length > 0 && (
                <svg className={styles.lines} width={totalW} height={layout.height}>
                  {lines.map((l) => (
                    <path
                      key={l.key}
                      d={l.d}
                      data-violated={l.violated ? 'true' : 'false'}
                      className={l.violated ? styles.lineBad : styles.lineOk}
                      fill="none"
                    />
                  ))}
                </svg>
              )}
            </div>
            {layout.heads.map((h) => (
              <div
                key={h.id}
                className={styles.groupHead}
                style={{ top: h.y, height: GROUP_H, width: LEFT_W + totalW }}
              >
                <span className={styles.groupName}>
                  {h.name} <span className={styles.groupCount}>{h.count}</span>
                </span>
              </div>
            ))}
            <div className={styles.rows}>
              {groups.map((g) => (
                <div key={g.id || 'all'} style={{ paddingTop: group !== 'none' ? GROUP_H : 0 }}>
                  {g.projects.map(renderRow)}
                </div>
              ))}
            </div>
          </div>
        </div>
      </div>
      <p id="tl-key-hint" className={base.srOnly}>
        Arrow keys move the dates by a day, Shift by a week. Alt changes the target, Ctrl and Alt the start.
        Enter saves. Escape or leaving the bar cancels.
      </p>
      <p id="tl-ms-hint" className={base.srOnly}>
        Left and right arrows move the milestone by a day, Shift by a week. Enter saves. Escape or leaving the
        marker cancels. Up and down arrows go to the next or previous milestone of the project.
      </p>
      <p className={base.srOnly} role="status" aria-live="polite">
        {live}
      </p>
      <table className={base.srOnly} aria-label="Project timeline, as a table">
        <thead>
          <tr>
            <th scope="col">Project</th>
            <th scope="col">Status</th>
            <th scope="col">Start</th>
            <th scope="col">Target</th>
            <th scope="col">Lead</th>
            <th scope="col">Health</th>
            <th scope="col">Milestones</th>
            {show.has('dependencies') && <th scope="col">Dependencies</th>}
          </tr>
        </thead>
        <tbody>
          {projects.map((p) => {
            const d = datesFor(p);
            const edges = (show.has('dependencies') ? (dependencies ?? []) : []).filter(
              (e) => e.blockerId === p.id || e.blockedId === p.id,
            );
            return (
              <tr key={p.id}>
                <th scope="row">{p.name}</th>
                <td>{p.status.name}</td>
                <td>{d.startDate ? fmt(d.startDate) : 'No start date'}</td>
                <td>{d.targetDate ? fmt(d.targetDate) : 'No target date'}</td>
                <td>{p.lead ? p.lead.name : 'No lead'}</td>
                <td>{HEALTH_LABEL[healthOf({ state: p.state, targetDate: d.targetDate }, today)]}</td>
                <td>
                  {(byProject.get(p.id) ?? []).map((m) => `${m.name} ${fmt(m.targetDate)}`).join('; ') ||
                    'None'}
                </td>
                {show.has('dependencies') && (
                  <td>
                    {edges
                      .map((e) => {
                        const out = e.blockerId === p.id;
                        const other = byId.get(out ? e.blockedId : e.blockerId);
                        const otherName = other?.name ?? (out ? e.blockedName : e.blockerName);
                        const a = byId.get(e.blockerId);
                        const b = byId.get(e.blockedId);
                        const bad = a && b && isViolated(a, b);
                        return `${out ? 'Blocks' : 'Blocked by'} ${otherName ?? 'a project'}${bad ? ' (dependency violated)' : ''}`;
                      })
                      .join('; ') || 'None'}
                  </td>
                )}
              </tr>
            );
          })}
        </tbody>
      </table>
    </div>
  );
}

function summary(d: Dates): string {
  if (d.startDate && d.targetDate) return `${formatDay(d.startDate)} to ${formatDay(d.targetDate)}`;
  if (d.targetDate) return `target ${formatDay(d.targetDate)}`;
  if (d.startDate) return `start ${formatDay(d.startDate)}`;
  return 'no dates';
}

function refusal(e: unknown): string {
  if (isConflict(e)) return 'This project changed while you moved it. The timeline shows the new dates.';
  if (e instanceof ApiError && e.status === 403) return 'You cannot change the dates of this project.';
  return errorMessage(e);
}

function milestoneRefusal(e: unknown): string {
  if (e instanceof ApiError && e.status === 403) return 'You cannot change this milestone.';
  return errorMessage(e);
}
