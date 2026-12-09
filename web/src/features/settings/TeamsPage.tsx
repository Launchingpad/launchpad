import { Fragment, useState } from 'react';
import { useProducts, useTeams } from '../../api/queries';
import ui from '../../styles/ui.module.css';
import { useIsOrgAdmin } from './access';
import { TeamCyclesControl } from './TeamCycles';
import { EmptyState, ErrorState, SkeletonRows } from '../../ui/States';
import { TeamForm } from './TeamForm';
import { TeamAutomationsDialog, automationSummary } from './TeamAutomations';
import { TeamInboundHooksDialog } from './TeamInboundHooks';
import { TeamTriageDialog, triageSummary } from './TeamTriage';
import { RecurringIssuesDialog } from './TeamRecurring';
import { RenameTeamDialog } from './TeamRename';
import { DeleteTeamDialog } from './TeamDelete';
import { touchClass } from './OrganisationPage';
import type { Team } from '../../api/types';
import styles from './settings.module.css';
import { SettingsCard, SettingsPage } from './SettingsParts';
import { buildGroups } from '../shell/sidebarGroups';

export function TeamsPage() {
  const teams = useTeams();
  const products = useProducts();
  const isAdmin = useIsOrgAdmin();
  const [cyclesError, setCyclesError] = useState<string | null>(null);
  const [renaming, setRenaming] = useState<string | null>(null);
  const renamingTeam: Team | undefined = teams.data?.find((t) => t.key === renaming);
  const [automating, setAutomating] = useState<string | null>(null);
  const automatingTeam: Team | undefined = teams.data?.find((t) => t.key === automating);
  const [hooking, setHooking] = useState<string | null>(null);
  const hookingTeam: Team | undefined = teams.data?.find((t) => t.key === hooking);
  const [triaging, setTriaging] = useState<string | null>(null);
  const triagingTeam: Team | undefined = teams.data?.find((t) => t.key === triaging);
  const [recurring, setRecurring] = useState<string | null>(null);
  const [deleting, setDeleting] = useState<string | null>(null);
  const deletingTeam: Team | undefined = teams.data?.find((t) => t.key === deleting);
  // The same groups as the sidebar (T18 #7, #8); the table waits for the products read (no flat flash); a failed read leaves the flat table.
  const groups = teams.data ? buildGroups(teams.data, products.data ?? []) : null;
  const colSpan = isAdmin ? 7 : 6;
  const teamRow = (t: Team, key: string) => (
    <tr key={key}>
      <td>
        <code>{t.key}</code>
      </td>
      <td>{t.name}</td>
      <td>
        <TeamCyclesControl team={t} canEdit={isAdmin} options onError={setCyclesError} />
      </td>
      <td>{automationSummary(t)}</td>
      <td>{triageSummary(t)}</td>
      <td>
        <button
          type="button"
          className={`${ui.btn} ${ui.ghost}`}
          aria-label={`Recurring issues for team ${t.key}`}
          onClick={() => setRecurring(t.key)}
        >
          Recurring issues
        </button>
      </td>
      {isAdmin && (
        <td>
          <button
            type="button"
            className={`${ui.btn} ${ui.ghost}`}
            aria-label={`Automations for team ${t.key}`}
            onClick={() => setAutomating(t.key)}
          >
            Automations
          </button>
          <button
            type="button"
            className={`${ui.btn} ${ui.ghost}`}
            aria-label={`Triage for team ${t.key}`}
            onClick={() => setTriaging(t.key)}
          >
            Triage
          </button>
          <button
            type="button"
            className={`${ui.btn} ${ui.ghost}`}
            aria-label={`Webhooks for team ${t.key}`}
            onClick={() => setHooking(t.key)}
          >
            Webhooks
          </button>
          <button
            type="button"
            className={`${ui.btn} ${ui.ghost}`}
            aria-label={`Rename team ${t.key}`}
            onClick={() => setRenaming(t.key)}
          >
            Rename
          </button>
          <button
            type="button"
            className={`${ui.btn} ${ui.ghost}`}
            aria-label={`Delete team ${t.key}`}
            onClick={() => setDeleting(t.key)}
          >
            Delete
          </button>
        </td>
      )}
    </tr>
  );
  return (
    <SettingsPage title="Teams">
      {teams.isPending || (products.isPending && !teams.isError) ? (
        <SkeletonRows n={3} />
      ) : teams.isError ? (
        <ErrorState error={teams.error} onRetry={() => void teams.refetch()} title="Could not load teams" />
      ) : teams.data.length === 0 ? (
        <EmptyState title="No teams yet">
          <p>Create the first team with the form below.</p>
        </EmptyState>
      ) : (
        <SettingsCard>
          <div className={touchClass}>
            <table className={`${styles.table} ${styles.fitTable}`}>
              <caption className="sr-only">Teams</caption>
              <thead>
                <tr>
                  <th scope="col">Key</th>
                  <th scope="col">Name</th>
                  <th scope="col">Cycles</th>
                  <th scope="col">Automations</th>
                  <th scope="col">Triage</th>
                  <th scope="col">Recurring</th>
                  {isAdmin && (
                    <th scope="col">
                      <span className="sr-only">Actions</span>
                    </th>
                  )}
                </tr>
              </thead>
              <tbody>
                {groups
                  ? groups.map((g) => (
                      <Fragment key={g.id}>
                        <tr>
                          <th scope="colgroup" colSpan={colSpan} className={styles.groupHeader}>
                            {g.name}{' '}
                            <span className={styles.groupCount}>
                              {g.teams.length} {g.teams.length === 1 ? 'team' : 'teams'}
                            </span>
                          </th>
                        </tr>
                        {g.teams.map((t) => teamRow(t, `${g.id}:${t.id}`))}
                      </Fragment>
                    ))
                  : teams.data.map((t) => teamRow(t, t.id))}
              </tbody>
            </table>
          </div>
        </SettingsCard>
      )}
      {cyclesError && (
        <p role="alert" className={`${ui.banner} ${ui.errorBanner}`}>
          {cyclesError}
        </p>
      )}
      {teams.data && teams.data.length > 0 && (
        <p className={ui.hint}>
          Cycles are time boxes of work. When you turn cycles off, the cycles that exist stay and keep their
          dates and issues. The job stops: it makes no new cycle, completes none and moves no open issue on.
          The team&apos;s Cycles link leaves the sidebar. When you turn cycles on again, the job continues the
          numbers from the highest cycle.
        </p>
      )}

      {automatingTeam && <TeamAutomationsDialog team={automatingTeam} onClose={() => setAutomating(null)} />}

      {hookingTeam && <TeamInboundHooksDialog team={hookingTeam} onClose={() => setHooking(null)} />}
      {recurring && <RecurringIssuesDialog teamKey={recurring} onClose={() => setRecurring(null)} />}
      {triagingTeam && <TeamTriageDialog team={triagingTeam} onClose={() => setTriaging(null)} />}

      {renamingTeam && <RenameTeamDialog team={renamingTeam} onClose={() => setRenaming(null)} />}

      {deletingTeam && <DeleteTeamDialog team={deletingTeam} onClose={() => setDeleting(null)} />}

      <TeamForm />
    </SettingsPage>
  );
}
