import { useEffect, useState } from 'react';
import {
  axisUnit,
  formatValue,
  headline,
  isTimeMeasure,
  summary,
  ticks,
  type Insights,
} from './insightsModel';
import styles from './insights.module.css';

const PAD = { l: 44, r: 12, t: 10, b: 40 };
const H = 240;
const colour = (i: number) => `var(--chart-${(i % 8) + 1})`;

/**
 * The bar graph (count, effort, or the median of a time measure): one column per slice, stacked by segment.
 * Inline SVG, like the burn-up chart. Each column is a link when the list can show its issues (`href`). The table
 * under the chart holds every number; the SVG is `role="img"` with a summary.
 */
export function BarChart({
  data,
  href,
  onOpen,
}: {
  data: Insights;
  href: (ref: string | null, dim: 'slice' | 'segment', key: string) => string | null;
  onOpen: (url: string) => void;
}) {
  const [box, setBox] = useState<HTMLDivElement | null>(null);
  const [w, setW] = useState(720);
  useEffect(() => {
    if (!box || typeof ResizeObserver === 'undefined') return;
    const measure = () => setW(Math.max(260, Math.round(box.clientWidth)));
    const ro = new ResizeObserver(measure);
    ro.observe(box);
    measure();
    return () => ro.disconnect();
  }, [box]);

  const time = isTimeMeasure(data.measure);
  // Per slice and per segment the height is the sum (count, effort) or the median (a time measure, not stackable).
  const stack = !time && data.segments.length > 0;
  const val = (s: { p50: number | null; sum: number }) => (time ? (s.p50 ?? 0) : s.sum);
  const totals = data.slices.map((s) =>
    stack ? s.segments.reduce((a, c) => a + val(c.stats), 0) : val(s.stats),
  );
  const unit = time ? axisUnit(Math.max(1, ...totals)) : { name: '', secs: 1 };
  const maxV = Math.max(1, ...totals) / unit.secs;
  const tk = ticks(maxV);
  const top = tk[tk.length - 1]!;
  const n = data.slices.length;
  const iw = w - PAD.l - PAD.r;
  const ih = H - PAD.t - PAD.b;
  const slot = n ? iw / n : iw;
  const bw = Math.max(2, Math.min(48, slot * 0.7));
  const y = (v: number) => PAD.t + ih - (v / top) * ih;
  const every = Math.max(1, Math.ceil(n / Math.max(2, Math.floor(iw / 70))));
  const tickText = (v: number) => `${v}${unit.name}`;

  return (
    <div className={styles.chartBox} ref={setBox}>
      <svg width={w} height={H} role="img" aria-label={summary(data)} className={styles.svg}>
        {tk.map((t) => (
          <g key={t}>
            <line x1={PAD.l} x2={w - PAD.r} y1={y(t)} y2={y(t)} className={styles.grid} />
            <text x={PAD.l - 6} y={y(t)} dy="0.32em" textAnchor="end" className={styles.axis}>
              {tickText(t)}
            </text>
          </g>
        ))}
        {data.slices.map((s, i) => {
          const cx = PAD.l + slot * i + slot / 2;
          const link = href(s.ref, 'slice', s.key);
          const parts = stack
            ? s.segments.map((c, j) => ({ v: val(c.stats), colour: colour(j), key: c.key }))
            : [{ v: val(s.stats), colour: colour(0), key: s.key }];
          let acc = 0;
          const bars = parts.map((p) => {
            const h = (p.v / unit.secs / top) * ih;
            const yy = y(acc / unit.secs + p.v / unit.secs);
            acc += p.v;
            return h > 0 ? (
              <rect key={p.key} x={cx - bw / 2} y={yy} width={bw} height={h} fill={p.colour} />
            ) : null;
          });
          const label =
            i % every === 0 ? (
              <text x={cx} y={H - PAD.b + 14} textAnchor="middle" className={styles.axis}>
                {s.label.length > 12 ? `${s.label.slice(0, 11)}…` : s.label}
              </text>
            ) : null;
          const name = `${s.label}: ${formatValue(data.measure, headline(data.measure, s.stats))}`;
          return link ? (
            <a
              key={s.key}
              href={link}
              aria-label={`${name}. Open the issues`}
              onClick={(e) => {
                if (e.metaKey || e.ctrlKey || e.shiftKey || e.button !== 0) return;
                e.preventDefault();
                onOpen(link);
              }}
            >
              <title>{name}</title>
              <rect x={cx - slot / 2} y={PAD.t} width={slot} height={ih} fill="transparent" />
              {bars}
              {label}
            </a>
          ) : (
            <g key={s.key}>
              <title>{name}</title>
              {bars}
              {label}
            </g>
          );
        })}
      </svg>
      {stack && data.segments.length > 0 && (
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
