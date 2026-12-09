import { useEffect, useRef, useState } from 'react';
import { Link, useNavigate } from 'react-router-dom';
import { useOrgSlug } from '../../api/org';
import { useTeams } from '../../api/queries';
import type { Dashboard, DashboardScope } from '../../api/types';
import { usePageTitle } from '../../lib/documentTitle';
import { IconChart } from '../../ui/Icons';
import { ErrorState, SkeletonRows } from '../../ui/States';
import ui from '../../styles/ui.module.css';
import { dashboardError, useCreateDashboard, useDashboards } from './queries';
import styles from './dashboards.module.css';

export const SCOPE_LABEL: Record<DashboardScope, string> = {
  personal: 'Personal',
  org: 'Workspace',
  team: 'Team',
};

function Section({ title, items, org }: { title: string; items: Dashboard[]; org: string }) {
  if (!items.length) return null;
  return (
    <section aria-label={title}>
      <h2 className={styles.sectionTitle}>{title}</h2>
      {items.map((d) => (
        <Link key={d.id} to={`/${org}/dashboards/${d.id}`} className={styles.row}>
          <IconChart />
          <span>{d.name}</span>
          {d.team && <span className={styles.tag}>{d.team}</span>}
          <span className={styles.rowDesc}>
            {d.widgetCount} {d.widgetCount === 1 ? 'widget' : 'widgets'}
          </span>
          {d.description && <span className={styles.rowDesc}>{d.description}</span>}
        </Link>
      ))}
    </section>
  );
}

/** The Dashboards page (LAUN-305): the dashboards the caller may read, and a form to make one. */
export function DashboardsPage() {
  usePageTitle('Dashboards');
  const org = useOrgSlug();
  const nav = useNavigate();
  const q = useDashboards();
  const teams = useTeams();
  const create = useCreateDashboard();
  const [open, setOpen] = useState(false);
  const [name, setName] = useState('');
  const [scope, setScope] = useState<DashboardScope>('personal');
  const [team, setTeam] = useState('');
  const nameRef = useRef<HTMLInputElement>(null);
  useEffect(() => {
    if (open) nameRef.current?.focus();
  }, [open]);

  if (q.isPending) return <SkeletonRows />;
  if (q.isError) return <ErrorState error={q.error} onRetry={() => void q.refetch()} />;
  const items = q.data;

  const submit = async (e: React.FormEvent) => {
    e.preventDefault();
    try {
      const d = await create.mutateAsync({
        name,
        scope,
        ...(scope === 'team' ? { team: team || teams.data?.[0]?.key } : {}),
      });
      nav(`/${org}/dashboards/${d.id}`);
    } catch {
      /* the error shows from create.error */
    }
  };

  return (
    <div className={styles.page}>
      <div className={styles.head}>
        <h1>Dashboards</h1>
        <span className={styles.grow} />
        <button
          type="button"
          className={`${ui.btn} ${ui.primary}`}
          aria-expanded={open}
          onClick={() => setOpen(!open)}
        >
          Create dashboard
        </button>
      </div>
      {open && (
        <form className={styles.form} aria-label="New dashboard" onSubmit={(e) => void submit(e)}>
          <label className={styles.field}>
            <span>Name</span>
            <input
              ref={nameRef}
              value={name}
              maxLength={100}
              required
              onChange={(e) => setName(e.target.value)}
            />
          </label>
          <label className={styles.field}>
            <span>Who can see it</span>
            <select value={scope} onChange={(e) => setScope(e.target.value as DashboardScope)}>
              <option value="personal">Only me</option>
              <option value="org">The whole workspace</option>
              <option value="team">A team</option>
            </select>
          </label>
          {scope === 'team' && (
            <label className={styles.field}>
              <span>Team</span>
              <select value={team} onChange={(e) => setTeam(e.target.value)}>
                {teams.data?.map((t) => (
                  <option key={t.id} value={t.key}>
                    {t.name}
                  </option>
                ))}
              </select>
            </label>
          )}
          <button
            type="submit"
            className={`${ui.btn} ${ui.primary}`}
            disabled={create.isPending || !name.trim() || (scope === 'team' && !(team || teams.data?.length))}
          >
            Create
          </button>
          {create.isError && (
            <p className={styles.error} role="alert">
              {dashboardError(create.error)}
            </p>
          )}
        </form>
      )}
      {items.length === 0 ? (
        <p className={styles.empty}>
          A dashboard is a page of saved insights. Make one, then use <strong>Add to dashboard</strong> on the{' '}
          <Link to={`/${org}/insights`}>Insights</Link> page.
        </p>
      ) : (
        <>
          <Section title="Personal" items={items.filter((d) => d.scope === 'personal')} org={org} />
          <Section title="Workspace" items={items.filter((d) => d.scope === 'org')} org={org} />
          <Section title="Teams" items={items.filter((d) => d.scope === 'team')} org={org} />
        </>
      )}
    </div>
  );
}
