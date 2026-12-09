import { Link, useParams } from 'react-router-dom';
import { useOrgSlug } from '../../api/org';
import { useCycles, useTeams } from '../../api/queries';
import { usePageTitle } from '../../lib/documentTitle';
import { cycleName } from '../cycles/cycles';
import { EmptyState, ErrorState, SkeletonRows } from '../../ui/States';
import { DocumentList } from './DocumentList';
import styles from './documentsPage.module.css';

/** `/:org/documents`: every document the caller can see, any parent (LAUN-381). */
export function DocumentsPage() {
  usePageTitle('Documents');
  return (
    <div className={styles.page}>
      <DocumentList
        parent={{ kind: 'org' }}
        showParent
        headingLevel={1}
        emptyHint="A document is a page of notes for the whole workspace, or for one project, team, issue or cycle."
      />
    </div>
  );
}

/** `/:org/team/:team/documents`: the documents attached to a team. A team the caller cannot see is not found. */
export function TeamDocumentsPage() {
  const org = useOrgSlug();
  const { team = '' } = useParams();
  const teams = useTeams();
  const row = teams.data?.find((t) => t.key.toLowerCase() === team.toLowerCase());
  usePageTitle(row ? `${row.key} documents` : 'Documents');
  if (teams.isPending) return <SkeletonRows />;
  if (teams.isError)
    return (
      <ErrorState error={teams.error} onRetry={() => void teams.refetch()} title="Could not load teams" />
    );
  if (!row) return <EmptyState title="Team not found" />;
  return (
    <div className={styles.page}>
      <nav aria-label="Breadcrumb" className={styles.crumb}>
        <Link to={`/${org}/team/${row.key}`}>{row.name}</Link>
      </nav>
      <DocumentList
        parent={{ kind: 'team', id: row.id }}
        parentLabel={`the team ${row.name}`}
        headingLevel={1}
        heading={`${row.key} documents`}
        emptyHint="Documents attached to this team are listed here."
      />
    </div>
  );
}

/** `/:org/team/:team/cycle/:number/documents`: the documents attached to one cycle. */
export function CycleDocumentsPage() {
  const org = useOrgSlug();
  const { team = '', number = '' } = useParams();
  const teams = useTeams();
  const row = teams.data?.find((t) => t.key.toLowerCase() === team.toLowerCase());
  const n = /^[1-9][0-9]{0,8}$/.test(number) ? Number(number) : undefined;
  const cycles = useCycles(row?.key, !!row?.cyclesEnabled);
  const cycle = cycles.data?.find((c) => c.number === n);
  usePageTitle(cycle ? `${cycleName(cycle)} documents` : 'Documents');
  if (teams.isPending || (row?.cyclesEnabled && cycles.isPending)) return <SkeletonRows />;
  if (teams.isError)
    return (
      <ErrorState error={teams.error} onRetry={() => void teams.refetch()} title="Could not load teams" />
    );
  if (cycles.isError)
    return (
      <ErrorState
        error={cycles.error}
        onRetry={() => void cycles.refetch()}
        title="Could not load the cycle"
      />
    );
  if (!row || !cycle) return <EmptyState title="Cycle not found" />;
  return (
    <div className={styles.page}>
      <nav aria-label="Breadcrumb" className={styles.crumb}>
        <Link to={`/${org}/team/${row.key}/cycle/${cycle.number}`}>{cycleName(cycle)}</Link>
      </nav>
      <DocumentList
        parent={{ kind: 'cycle', id: cycle.id }}
        parentLabel={`${cycleName(cycle)} of ${row.name}`}
        headingLevel={1}
        heading={`${cycleName(cycle)} documents`}
        emptyHint="Documents attached to this cycle are listed here."
      />
    </div>
  );
}
