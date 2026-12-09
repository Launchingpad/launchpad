import { useCallback, useEffect, useMemo } from 'react';
import { Link, Navigate, useParams, useSearchParams } from 'react-router-dom';
import { useQueryClient } from '@tanstack/react-query';
import { useOrgSlug } from '../../api/org';
import { keys } from '../../api/keys';
import type { Session } from '../../api/types';
import { useAllStates, useFocusSets, useTeams } from '../../api/queries';
import { EmptyState } from '../../ui/States';
import { IssueBrowser } from './IssueBrowser';
import { parseFilters, writeFilters, type IssueFilters } from './filters';
import { placeKey, useRememberedView } from './viewPrefs';
import { FavoriteStar } from '../favorites/FavoriteStar';
import { usePageTitle } from '../../lib/documentTitle';
import {
  MY_TABS,
  NO_FOCUS,
  MY_TAB_NAMES,
  isMyTab,
  myPlace,
  readMyTab,
  saveMyTab,
  tabQuery,
  type MyTab,
} from './myIssues';
import { useUi } from '../shell/ui-context';
import { useIsOrgAdmin } from '../settings/access';
import { TeamForm } from '../settings/TeamForm';
import { NoTeamAccess } from './NoTeamAccess';
import ui from '../../styles/ui.module.css';
import styles from './issues.module.css';

/** LAUN-292: the tab row of My issues. Links, so Back and a reload keep the tab; the page remembers the last one. */
function MyIssuesTabs({ org, tab }: { org: string; tab: MyTab }) {
  return (
    <nav aria-label="My issues" className={styles.myTabs}>
      {MY_TABS.map((t) => (
        <Link
          key={t}
          to={`/${org}/my-issues/${t}`}
          replace
          aria-current={t === tab ? 'page' : undefined}
          className={`${styles.myTab} ${t === tab ? styles.myTabOn : ''}`}
        >
          {MY_TAB_NAMES[t]}
        </Link>
      ))}
    </nav>
  );
}

export function IssuesPage({ scope }: { scope: 'all' | 'mine' | 'team' }) {
  const params = useParams();
  const org = useOrgSlug();
  const qc = useQueryClient();
  const user = qc.getQueryData<Session | null>(keys.session)?.user.id ?? 'anon';
  // My issues: the tab is in the path (`/my-issues/created`); with none, the last one of this device.
  const tab: MyTab | undefined =
    scope !== 'mine' ? undefined : isMyTab(params.tab) ? params.tab : readMyTab(org, user);
  const badTab = scope === 'mine' && params.tab !== undefined && !isMyTab(params.tab);
  const [sp, setSp] = useSearchParams();
  const { openCreate } = useUi();
  const parsed = useMemo(() => parseFilters(sp), [sp]);
  const teamKey = scope === 'team' ? params.team : undefined;
  const write = useCallback(
    (f: IssueFilters) => {
      const next = writeFilters({
        ...f,
        team: teamKey ? undefined : f.team,
        assignee: scope === 'mine' && tab === 'assigned' ? undefined : f.assignee,
      });
      setSp(next, { replace: true });
    },
    [setSp, scope, teamKey, tab],
  );
  // LAUN-109: the layout and the sort are remembered for each place (all issues, mine, each team).
  const place = scope === 'team' ? placeKey('team', teamKey ?? '') : tab ? myPlace(tab) : scope;
  const remembered = useRememberedView(place, sp, parsed, write);
  const filters: IssueFilters = useMemo(
    () => ({
      ...remembered.filters,
      team: teamKey ?? remembered.filters.team,
      assignee: scope === 'mine' && tab === 'assigned' ? 'me' : remembered.filters.assignee,
    }),
    [remembered.filters, scope, teamKey, tab],
  );
  const setFilters = remembered.setFilters;

  const { teams } = useAllStates();
  useEffect(() => {
    if (tab && params.tab === tab) saveMyTab(org, user, tab);
  }, [tab, params.tab, org, user]);
  // The Assigned list is grouped in focus order (a list only: the board keeps its status columns).
  const focusOn = tab === 'assigned' && filters.view !== 'board';
  const focus = useFocusSets(focusOn);
  const teamsQuery = useTeams();
  const isAdmin = useIsOrgAdmin();
  const thisTeam =
    scope === 'team' ? teams.find((t) => t.key.toLowerCase() === teamKey?.toLowerCase()) : undefined;
  const noTeams = teamsQuery.isSuccess && teamsQuery.data.length === 0;
  const heading =
    scope === 'mine'
      ? 'My issues'
      : scope === 'team'
        ? (teams.find((t) => t.key.toLowerCase() === teamKey?.toLowerCase())?.name ?? teamKey ?? 'Team')
        : 'All issues';

  // A team page whose key matches no team, once the teams have loaded, is Not found.
  const unknownTeam =
    scope === 'team' &&
    teamsQuery.isSuccess &&
    !teamsQuery.data.some((t) => t.key.toLowerCase() === teamKey?.toLowerCase());
  usePageTitle(unknownTeam ? 'Not found' : scope === 'all' ? 'Issues' : heading);

  // A hidden team (decisions-T20 #72) is not in the list either, so it reads the same as a missing one.
  if (unknownTeam) return <EmptyState title="Team not found" />;
  if (badTab) return <Navigate to={`/${org}/my-issues`} replace />;

  return (
    <IssueBrowser
      filters={filters}
      onChange={setFilters}
      onResetView={remembered.customised ? remembered.resetView : undefined}
      columns={remembered.columns}
      onColumnsChange={remembered.setColumns}
      display={remembered.display}
      onDisplayChange={remembered.setDisplay}
      title={
        <>
          <h1 className={`${styles.h1} ${styles.listTitle}`}>{heading}</h1>
          {thisTeam && <FavoriteStar kind="team" targetId={thisTeam.id} name={thisTeam.name} />}
        </>
      }
      lockAssignee={scope === 'mine' && tab === 'assigned'}
      tabs={tab ? <MyIssuesTabs org={org} tab={tab} /> : undefined}
      extra={tab ? tabQuery(tab) : undefined}
      focus={focusOn ? (focus.data ?? (focus.isError ? NO_FOCUS : null)) : undefined}
      lockTeam={teamKey}
      blocked={
        noTeams ? (
          // an issue needs a team. A new org (invite or sign-up) can have none. An admin sees every team (T20 #2),
          // so for an admin the org has none. A member cannot tell an empty org from no access (T20 #73), and
          // gets one text for both, with no "request access" control (#77).
          isAdmin ? (
            <EmptyState title="This organisation has no team yet">
              <p>An issue needs a team. Create the first team here.</p>
              <TeamForm />
            </EmptyState>
          ) : (
            <NoTeamAccess />
          )
        ) : undefined
      }
      emptyTitle={
        tab === 'created'
          ? 'You have not created an issue yet'
          : tab === 'subscribed'
            ? 'You are not subscribed to an issue'
            : tab === 'activity'
              ? 'Nothing yet: an issue shows here when it is assigned to you, you comment on it or you are mentioned'
              : tab === 'assigned'
                ? 'Nothing is assigned to you'
                : 'No issues yet'
      }
      emptyNone={
        <button
          type="button"
          className={`${ui.btn} ${ui.primary}`}
          onClick={() => openCreate({ team: teamKey })}
        >
          Create the first issue
        </button>
      }
    />
  );
}
