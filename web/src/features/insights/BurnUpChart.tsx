import { useEffect, useState } from 'react';
import { ticks, type BurnupPoint } from './insightsModel';
import styles from './insights.module.css';

const PAD = { l: 44, r: 12, t: 10, b: 40 };
const H = 240;

/** The text a screen reader gets: the end values and what is left, then the table holds every period. */
export function burnupSummary(points: BurnupPoint[], unit: string): string {
  if (!points.length) return `Burn-up: no issues match.`;
  const last = points[points.length - 1]!;
  return `Burn-up over ${points.length} ${points.length === 1 ? 'period' : 'periods'}, ${points[0]!.label} to ${last.label}: scope ${last.scope} ${unit}, done ${last.done} ${unit}, ${Math.max(0, last.scope - last.done)} ${unit} left.`;
}

/**
 * The burn-up chart (LAUN-426): two running totals, scope (created, dashed) and done (completed, solid), over the
 * same periods. Inline SVG like the bar chart. The line style differs as well as the colour, so it reads without
 * colour. The table under it ({@link BurnUpTable}) holds every number.
 */
export function BurnUpChart({ points, unit }: { points: BurnupPoint[]; unit: string }) {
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

  const tk = ticks(Math.max(1, ...points.map((p) => Math.max(p.scope, p.done))));
  const top = tk[tk.length - 1]!;
  const n = points.length;
  const iw = w - PAD.l - PAD.r;
  const ih = H - PAD.t - PAD.b;
  const x = (i: number) => PAD.l + (n <= 1 ? iw / 2 : (iw * i) / (n - 1));
  const y = (v: number) => PAD.t + ih - (v / top) * ih;
  const every = Math.max(1, Math.ceil(n / Math.max(2, Math.floor(iw / 70))));
  const line = (pick: (p: BurnupPoint) => number) =>
    points.map((p, i) => `${i === 0 ? 'M' : 'L'}${x(i).toFixed(1)} ${y(pick(p)).toFixed(1)}`).join(' ');

  return (
    <div className={styles.chartBox} ref={setBox}>
      <svg width={w} height={H} role="img" aria-label={burnupSummary(points, unit)} className={styles.svg}>
        {tk.map((t) => (
          <g key={t}>
            <line x1={PAD.l} x2={w - PAD.r} y1={y(t)} y2={y(t)} className={styles.grid} />
            <text x={PAD.l - 6} y={y(t)} dy="0.32em" textAnchor="end" className={styles.axis}>
              {t}
            </text>
          </g>
        ))}
        {points.map((p, i) =>
          i % every === 0 ? (
            <text key={p.key} x={x(i)} y={H - PAD.b + 14} textAnchor="middle" className={styles.axis}>
              {p.label.length > 12 ? `${p.label.slice(0, 11)}…` : p.label}
            </text>
          ) : null,
        )}
        {n > 0 && (
          <>
            <path
              d={line((p) => p.scope)}
              fill="none"
              stroke="var(--chart-1)"
              strokeWidth={2}
              strokeDasharray="6 4"
            />
            <path d={line((p) => p.done)} fill="none" stroke="var(--chart-2)" strokeWidth={2} />
          </>
        )}
        {points.map((p, i) => (
          <g key={`${p.key}-dot`}>
            <title>{`${p.label}: scope ${p.scope}, done ${p.done}`}</title>
            <rect x={x(i) - 6} y={PAD.t} width={12} height={ih} fill="transparent" />
            {(n <= 40 || i === n - 1) && (
              <>
                <circle cx={x(i)} cy={y(p.scope)} r={3} fill="var(--chart-1)" />
                <circle cx={x(i)} cy={y(p.done)} r={3} fill="var(--chart-2)" />
              </>
            )}
          </g>
        ))}
      </svg>
      <ul className={styles.legend} aria-label="Lines">
        <li>
          <i
            className={styles.swatch}
            style={{ background: 'transparent', border: '2px dashed var(--chart-1)', height: 0 }}
          />{' '}
          Scope (created, dashed)
        </li>
        <li>
          <i className={styles.swatch} style={{ background: 'var(--chart-2)' }} /> Done (completed)
        </li>
      </ul>
    </div>
  );
}

/** Every number of the chart, as a real table. */
export function BurnUpTable({ points, unit }: { points: BurnupPoint[]; unit: string }) {
  return (
    <table className={styles.table}>
      <caption className={styles.caption}>
        Burn-up in {unit}: running totals at the end of each period.
      </caption>
      <thead>
        <tr>
          <th scope="col">Period</th>
          <th scope="col">Scope</th>
          <th scope="col">Done</th>
          <th scope="col">Left</th>
        </tr>
      </thead>
      <tbody>
        {points.map((p) => (
          <tr key={p.key}>
            <th scope="row">{p.label}</th>
            <td>{p.scope}</td>
            <td>{p.done}</td>
            <td>{Math.max(0, p.scope - p.done)}</td>
          </tr>
        ))}
      </tbody>
    </table>
  );
}
