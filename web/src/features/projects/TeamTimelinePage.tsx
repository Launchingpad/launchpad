import { Link, useParams } from 'react-router-dom';
import { useTeams } from '../../api/queries';
import { useOrgSlug } from '../../api/org';
import { usePageTitle } from '../../lib/documentTitle';
import { EmptyState, ErrorState, Spinner } from '../../ui/States';
import { ScopedTimeline } from './ScopedTimeline';
import { useAllProjects } from './queries';
import styles from './projects.module.css';

/**
 * `/:org/team/:team/timeline` (LAUN-370, decisions-T139): the projects that list the team, on the T92 timeline.
 * The project list is the one the server already scopes by team access (T20); a team the caller cannot see is
 * "not found", like an unknown key.
 */
export function TeamTimelinePage() {
  const { team: key = '' } = useParams();
  const org = useOrgSlug();
  const teams = useTeams();
  const projects = useAllProjects();
  const team = teams.data?.find((t) => t.key.toLowerCase() === key.toLowerCase());
  usePageTitle(team ? `${team.name} timeline` : 'Timeline');
  if (teams.isPending || projects.isPending) return <Spinner label="Loading the timeline" />;
  if (teams.isError) return <ErrorState error={teams.error} onRetry={() => void teams.refetch()} />;
  if (!team)
    return (
      <EmptyState title="Team not found">
        <p>
          It may not exist, or you cannot see it. <Link to={`/${org}/projects`}>Back to projects</Link>
        </p>
      </EmptyState>
    );
  if (projects.isError)
    return (
      <ErrorState
        error={projects.error}
        onRetry={() => void projects.refetch()}
        title="Could not load the projects"
      />
    );
  const rows = projects.data.filter((p) => p.teams.some((t) => t.key === team.key));
  return (
    <div className={styles.page}>
      <h1>{team.name} timeline</h1>
      {rows.length === 0 ? (
        <EmptyState title="No projects for this team yet" />
      ) : (
        <ScopedTimeline projects={rows} />
      )}
    </div>
  );
}
