import { Link } from 'react-router-dom';
import { ErrorState } from '../../ui/States';
import { graphRange, predictionText, xFrac, yTop } from './graphModel';
import { useProjectGraph, type ProjectGraphData } from './queries';
import styles from './projects.module.css';

const W = 640;
const H = 170;
const PAD = { l: 34, r: 12, t: 10, b: 20 };

function line(pts: { x: number; y: number }[]): string {
  return pts.map((p, i) => `${i ? 'L' : 'M'}${p.x.toFixed(1)} ${p.y.toFixed(1)}`).join(' ');
}

function Chart({ g }: { g: ProjectGraphData }) {
  const range = graphRange(g)!;
  const top = yTop(g);
  const iw = W - PAD.l - PAD.r;
  const ih = H - PAD.t - PAD.b;
  const x = (d: string) => PAD.l + xFrac(range, d) * iw;
  const y = (v: number) => PAD.t + ih - (v / top) * ih;
  const series = (pick: (p: ProjectGraphData['points'][number]) => number) =>
    line(g.points.map((p) => ({ x: x(p.date), y: y(pick(p)) })));
  const maxWeek = Math.max(1, ...g.weeks.map((w) => w.completedPoints));
  const first = g.points[0]!.date;
  const last = g.points[g.points.length - 1]!.date;
  return (
    <>
      <ul className={styles.graphLegend} aria-hidden="true">
        <li>
          <i className={styles.gScope} /> Scope
        </li>
        <li>
          <i className={styles.gStarted} /> Started
        </li>
        <li>
          <i className={styles.gDone} /> Completed
        </li>
        {g.targetDate && (
          <li>
            <i className={styles.gTarget} /> Target date
          </li>
        )}
      </ul>
      <div className={styles.graphScroll}>
        <svg
          viewBox={`0 0 ${W} ${H}`}
          role="img"
          aria-label="Project graph: scope, started and completed points over time"
          className={styles.graphSvg}
        >
          <line x1={PAD.l} x2={W - PAD.r} y1={y(0)} y2={y(0)} className={styles.gAxis} />
          <text x={PAD.l - 4} y={y(top) + 4} textAnchor="end" className={styles.gText}>
            {top}
          </text>
          <text x={PAD.l - 4} y={y(0)} textAnchor="end" className={styles.gText}>
            0
          </text>
          <text x={PAD.l} y={H - 4} className={styles.gText}>
            {first}
          </text>
          <text x={W - PAD.r} y={H - 4} textAnchor="end" className={styles.gText}>
            {last}
          </text>
          {g.points
            .filter((p) => p.scopeDrop > 0)
            .map((p) => (
              <line
                key={p.date}
                x1={x(p.date)}
                x2={x(p.date)}
                y1={y(p.scopePoints)}
                y2={y(p.scopePoints + p.scopeDrop)}
                className={styles.gDrop}
              >
                <title>{`Scope dropped by ${p.scopeDrop} on ${p.date}`}</title>
              </line>
            ))}
          {g.targetDate && (
            <line
              x1={x(g.targetDate)}
              x2={x(g.targetDate)}
              y1={PAD.t}
              y2={y(0)}
              className={styles.gTargetLine}
              data-testid="target-line"
            />
          )}
          <path d={series((p) => p.scopePoints)} className={styles.gScopeLine} />
          <path d={series((p) => p.startedPoints + p.completedPoints)} className={styles.gStartedLine} />
          <path d={series((p) => p.completedPoints)} className={styles.gDoneLine} />
        </svg>
      </div>
      <table className={styles.srOnly}>
        <caption>Project graph data, points by day</caption>
        <thead>
          <tr>
            <th scope="col">Date</th>
            <th scope="col">Scope</th>
            <th scope="col">Started</th>
            <th scope="col">Completed</th>
          </tr>
        </thead>
        <tbody>
          {g.points.map((p) => (
            <tr key={p.date}>
              <th scope="row">{p.date}</th>
              <td>{p.scopePoints}</td>
              <td>{p.startedPoints}</td>
              <td>{p.completedPoints}</td>
            </tr>
          ))}
        </tbody>
      </table>
      <h3 className={styles.subHead}>Completed per week</h3>
      <ul className={styles.weekBars}>
        {g.weeks.map((w) => (
          <li key={w.weekStart} title={`Week of ${w.weekStart}: ${w.completedPoints} points`}>
            <span
              className={styles.weekBar}
              style={{ height: `${Math.round((w.completedPoints / maxWeek) * 100)}%` }}
            />
            <span className={styles.weekLabel}>{w.weekStart.slice(5)}</span>
            <span
              className={styles.srOnly}
            >{`Week of ${w.weekStart}: ${w.completedPoints} points completed`}</span>
          </li>
        ))}
      </ul>
    </>
  );
}

function Breakdown({
  title,
  rows,
  hrefOf,
}: {
  title: string;
  rows: ProjectGraphData['breakdown']['assignees'];
  hrefOf: (r: ProjectGraphData['breakdown']['assignees'][number]) => string | null;
}) {
  if (rows.length === 0) return null;
  return (
    <table className={styles.breakdown}>
      <caption>{title}</caption>
      <thead>
        <tr>
          <th scope="col">{title.replace('By ', '')}</th>
          <th scope="col">Done</th>
          <th scope="col">Scope</th>
          <th scope="col">Percent</th>
          <th scope="col">
            <span className={styles.srOnly}>Filter</span>
          </th>
        </tr>
      </thead>
      <tbody>
        {rows.map((r) => {
          const href = hrefOf(r);
          return (
            <tr key={r.id ?? 'none'}>
              <td>{r.name}</td>
              <td>{r.completed}</td>
              <td>{r.scope}</td>
              <td>{r.percent}%</td>
              <td>{href && <Link to={href}>Filter</Link>}</td>
            </tr>
          );
        })}
      </tbody>
    </table>
  );
}

/** The project graph (LAUN-306, decisions-T84): lines, weekly bars, target date, breakdown and prediction. */
export function ProjectGraph({
  projectId,
  orgSlug,
  noIssues = false,
}: {
  projectId: string;
  orgSlug: string;
  /** The project has no issue at all. */
  noIssues?: boolean;
}) {
  const q = useProjectGraph(projectId);
  if (q.isPending) return null;
  if (q.isError)
    return (
      <section aria-labelledby="graph-h" className={styles.graph}>
        <h2 id="graph-h" className={styles.h2}>
          Graph
        </h2>
        <ErrorState error={q.error} onRetry={() => void q.refetch()} title="Could not load the graph" />
      </section>
    );
  const g = q.data;
  const base = `/${orgSlug}/projects/${projectId}`;
  return (
    <section aria-labelledby="graph-h" className={styles.graph}>
      <h2 id="graph-h" className={styles.h2}>
        Graph
      </h2>
      {noIssues ? (
        <p className={styles.graphEmpty}>Add issues to start the graph.</p>
      ) : g.points.length < 2 ? (
        <p className={styles.graphEmpty}>The graph needs at least two days.</p>
      ) : (
        <Chart g={g} />
      )}
      <p className={styles.graphPrediction}>{predictionText(g.prediction, g.targetDate)}</p>
      <div className={styles.breakdowns}>
        <Breakdown
          title="By assignee"
          rows={g.breakdown.assignees}
          hrefOf={(r) => (r.username ? `${base}?assignee=${encodeURIComponent(r.username)}` : null)}
        />
        <Breakdown
          title="By label"
          rows={g.breakdown.labels}
          hrefOf={(r) => (r.id ? `${base}?label=${encodeURIComponent(r.name)}` : null)}
        />
      </div>
    </section>
  );
}
