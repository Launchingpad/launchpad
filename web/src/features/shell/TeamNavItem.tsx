import { Link, NavLink, useMatch, useNavigate } from 'react-router-dom';
import type { Team } from '../../api/types';
import { useOrgSlug } from '../../api/org';
import { useTriageCounts } from '../../api/queries';
import { useIsOrgAdmin } from '../settings/access';
import { CyclesNavLink } from '../cycles/CyclesNavLink';
import { Menu } from '../../ui/Menu';
import { IconMore } from '../../ui/Icons';
import styles from './shell.module.css';

/** A team in the sidebar, with a `...` menu for an org admin (LAUN-15). */
export function TeamNavItem({
  team,
  link,
  inGroup,
}: {
  team: Pick<Team, 'id' | 'key' | 'name' | 'cyclesEnabled'>;
  link: (s: { isActive: boolean }) => string;
  /** The product group this row is in. It names the row's menu and cycles group, so two rows of one team differ. */
  inGroup?: string;
}) {
  const org = useOrgSlug();
  const nav = useNavigate();
  // Only an org admin can open the Teams settings page (a platform admin who is not an org admin sees
  // the Platform page only), so only an org admin gets the menu.
  const isAdmin = useIsOrgAdmin();
  const onReleases = useMatch('/:org/team/:team/releases');
  const releasesHere = onReleases?.params.team?.toLowerCase() === team.key.toLowerCase();
  const onTimeline = useMatch('/:org/team/:team/timeline');
  const timelineHere = onTimeline?.params.team?.toLowerCase() === team.key.toLowerCase();
  const onArchive = useMatch('/:org/team/:team/archive');
  const archiveHere = onArchive?.params.team?.toLowerCase() === team.key.toLowerCase();
  const onDocs = useMatch('/:org/team/:team/documents');
  const docsHere = onDocs?.params.team?.toLowerCase() === team.key.toLowerCase();
  const onTriage = useMatch('/:org/team/:team/triage');
  const triageHere = onTriage?.params.team?.toLowerCase() === team.key.toLowerCase();
  // LAUN-281: the open Triage issues of this team, without the caller's own snoozes. No row, no badge.
  const triageCount = useTriageCounts().data?.find((c) => c.teamId === team.id)?.count ?? 0;
  return (
    <>
      <div className={`${styles.teamRow} ${isAdmin ? styles.teamRowMenu : ''}`}>
        <NavLink to={`/${org}/team/${team.key}`} end className={link}>
          <span className={styles.key}>{team.key}</span> <span className={styles.teamName}>{team.name}</span>
        </NavLink>
        {isAdmin && (
          <div className={styles.teamMore}>
            <Menu
              label={inGroup ? `${team.name} team options in ${inGroup}` : `${team.name} team options`}
              trigger={<IconMore />}
              hideChevron
              align="right"
              triggerClassName={styles.teamMoreBtn}
              items={[{ label: 'Team settings', onSelect: () => nav(`/${org}/settings/teams`) }]}
            />
          </div>
        )}
      </div>
      <CyclesNavLink team={team} inGroup={inGroup} />
      <Link
        to={`/${org}/team/${team.key}/documents`}
        aria-current={docsHere ? 'page' : undefined}
        className={`${styles.link} ${docsHere ? styles.active : ''} ${styles.sub}`}
        aria-label={`Documents of ${team.key}`}
      >
        Documents
      </Link>
      <Link
        to={`/${org}/team/${team.key}/triage`}
        aria-current={triageHere ? 'page' : undefined}
        className={`${styles.link} ${triageHere ? styles.active : ''} ${styles.sub}`}
        aria-label={`${team.key} Triage${triageCount > 0 ? `, ${triageCount} open` : ''}`}
      >
        Triage
        {triageCount > 0 && (
          <span className={styles.triageBadge} data-testid={`triage-badge-${team.key}`} aria-hidden="true">
            {triageCount > 99 ? '99+' : triageCount}
          </span>
        )}
      </Link>
      <Link
        to={`/${org}/team/${team.key}/releases`}
        aria-current={releasesHere ? 'page' : undefined}
        className={`${styles.link} ${releasesHere ? styles.active : ''} ${styles.sub}`}
        aria-label={`Releases of ${team.key}`}
      >
        Releases
      </Link>
      <Link
        to={`/${org}/team/${team.key}/timeline`}
        aria-current={timelineHere ? 'page' : undefined}
        className={`${styles.link} ${timelineHere ? styles.active : ''} ${styles.sub}`}
        aria-label={`Timeline of ${team.key}`}
      >
        Timeline
      </Link>
      <Link
        to={`/${org}/team/${team.key}/archive`}
        aria-current={archiveHere ? 'page' : undefined}
        className={`${styles.link} ${archiveHere ? styles.active : ''} ${styles.sub}`}
        aria-label={`${team.key} archive`}
      >
        Archive
      </Link>
    </>
  );
}
