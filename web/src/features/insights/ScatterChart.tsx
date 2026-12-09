import { useEffect, useId, useRef, useState, type KeyboardEvent } from 'react';
import {
  axisUnit,
  formatDuration,
  scatterModel,
  scatterNext,
  summary,
  ticks,
  type Insights,
  type ScatterKey,
} from './insightsModel';
import styles from './insights.module.css';

const PAD = { l: 48, r: 44, t: 10, b: 26 };
const H = 280;
const colour = (i: number) => `var(--chart-${(i % 8) + 1})`;

/**
 * The scatterplot of a time measure: one dot per issue (x is when, y is how long) with the 25th, 50th, 75th and
 * 95th percentile lines. A dot opens its issue. The table under the chart holds the numbers. With the keyboard the
 * chart is one tab stop (`scatterNext`): the arrows move between the dots, Enter opens the active one, and a status
 * line says which dot is active; the dots stay links for the mouse and are not tab stops (up to 1,000 of them).
 */
export function ScatterChart({
  data,
  issueHref,
  onOpen,
}: {
  data: Insights;
  issueHref: (identifier: string) => string;
  onOpen: (url: string) => void;
}) {
  const [box, setBox] = useState<HTMLDivElement | null>(null);
  const [w, setW] = useState(720);
  const [active, setActive] = useState<string | null>(null);
  const hintId = useId();
  const pointer = useRef(false); // the focus came from a mouse press: no ring then
  useEffect(() => {
    if (!box || typeof ResizeObserver === 'undefined') return;
    const measure = () => setW(Math.max(260, Math.round(box.clientWidth)));
    const ro = new ResizeObserver(measure);
    ro.observe(box);
    measure();
    return () => ro.disconnect();
  }, [box]);

  const m = scatterModel(data);
  if (!m) return <p className={styles.empty}>No issues have a value for this measure.</p>;
  const unit = axisUnit(m.yMax);
  const tk = ticks(m.yMax / unit.secs);
  const top = tk[tk.length - 1]!;
  const iw = w - PAD.l - PAD.r;
  const ih = H - PAD.t - PAD.b;
  const span = Math.max(1, m.tMax - m.tMin);
  const x = (t: number) => PAD.l + ((t - m.tMin) / span) * iw;
  const y = (sec: number) => PAD.t + ih - (sec / unit.secs / top) * ih;
  const segIndex = new Map(data.segments.map((s, i) => [s.key, i]));
  const date = (t: number) => new Date(t).toISOString().slice(0, 10);
  const current = m.points.find((p) => p.id === active) ?? null;
  const onKeyDown = (e: KeyboardEvent<HTMLDivElement>) => {
    // A dot link that has the focus (a mouse click) keeps its own keys.
    if (e.target !== e.currentTarget || e.altKey || e.ctrlKey || e.metaKey) return;
    if (e.key === 'Enter' || e.key === ' ') {
      if (!current) return;
      e.preventDefault();
      onOpen(issueHref(current.identifier));
      return;
    }
    if (!['ArrowRight', 'ArrowLeft', 'ArrowUp', 'ArrowDown', 'Home', 'End'].includes(e.key)) return;
    e.preventDefault();
    setActive(scatterNext(m, current?.id ?? null, e.key as ScatterKey));
  };

  return (
    <div
      className={styles.chartBox}
      ref={setBox}
      tabIndex={0}
      role="group"
      aria-label="Dots of the scatterplot"
      aria-describedby={hintId}
      onKeyDown={onKeyDown}
      onMouseDown={() => {
        pointer.current = true;
      }}
      onFocus={(e) => {
        const byMouse = pointer.current;
        pointer.current = false;
        // Only a keyboard focus picks the first dot: a click on the chart must not draw a ring.
        if (e.target === e.currentTarget && !byMouse && current === null)
          setActive(scatterNext(m, null, 'Home'));
      }}
      onBlur={(e) => {
        // The ring and the status line follow the focus: clear them when it leaves the chart.
        if (!e.currentTarget.contains(e.relatedTarget as Node | null)) setActive(null);
      }}
    >
      <p id={hintId} className="sr-only">
        Arrow left and right move through the dots in time order, up and down by value. Home and End go to the
        first and last dot. Enter opens the issue.
      </p>
      <p className="sr-only" aria-live="polite" aria-atomic="true" data-testid="scatter-active">
        {current
          ? `${current.identifier}: ${formatDuration(current.y)}, ${date(current.t)}. Dot ${
              [...m.points]
                .sort((a, b) => a.t - b.t || a.id.localeCompare(b.id))
                .findIndex((p) => p.id === current.id) + 1
            } of ${m.points.length} in time order.`
          : ''}
      </p>
      <svg width={w} height={H} role="img" aria-label={summary(data)} className={styles.svg}>
        {tk.map((t) => (
          <g key={t}>
            <line
              x1={PAD.l}
              x2={w - PAD.r}
              y1={y(t * unit.secs)}
              y2={y(t * unit.secs)}
              className={styles.grid}
            />
            <text x={PAD.l - 6} y={y(t * unit.secs)} dy="0.32em" textAnchor="end" className={styles.axis}>
              {t}
              {unit.name}
            </text>
          </g>
        ))}
        <text x={PAD.l} y={H - 8} className={styles.axis}>
          {date(m.tMin)}
        </text>
        <text x={w - PAD.r} y={H - 8} textAnchor="end" className={styles.axis}>
          {date(m.tMax)}
        </text>
        {m.lines.map((l) => (
          <g key={l.name}>
            <line
              x1={PAD.l}
              x2={w - PAD.r}
              y1={y(l.y)}
              y2={y(l.y)}
              className={l.name === 'p50' ? styles.pctMedian : styles.pct}
            />
            <text x={w - PAD.r + 4} y={y(l.y)} dy="0.32em" className={styles.axis}>
              {l.name}
            </text>
          </g>
        ))}
        {m.points.map((p) => {
          const link = issueHref(p.identifier);
          const c = p.seg !== null ? colour(segIndex.get(p.seg) ?? 0) : 'var(--accent)';
          return (
            <a
              key={p.id}
              href={link}
              tabIndex={-1}
              aria-label={`${p.identifier}: ${formatDuration(p.y)}. Open the issue`}
              onClick={(e) => {
                if (e.metaKey || e.ctrlKey || e.shiftKey || e.button !== 0) return;
                e.preventDefault();
                onOpen(link);
              }}
            >
              <title>{`${p.identifier}: ${formatDuration(p.y)}`}</title>
              <circle cx={x(p.t)} cy={y(p.y)} r={4} fill={c} fillOpacity={0.8} stroke="var(--bg)" />
              {p.id === active && (
                <circle cx={x(p.t)} cy={y(p.y)} r={8} fill="none" stroke="var(--text)" strokeWidth={2} />
              )}
            </a>
          );
        })}
      </svg>
      {data.segments.length > 0 && (
        <ul className={styles.legend} aria-label="Segments">
          {data.segments.map((c, j) => (
            <li key={c.key}>
              <i className={styles.swatch} style={{ background: colour(j) }} /> {c.label}
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}
