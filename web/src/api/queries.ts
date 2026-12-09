import {
  useInfiniteQuery,
  useMutation,
  useQueries,
  useQuery,
  useQueryClient,
  type InfiniteData,
  type QueryClient,
} from '@tanstack/react-query';
import { useCallback, useMemo, useRef } from 'react';
import { withPrefs } from '../lib/prefs';
import { client, unwrap } from './client';
import { refreshProjectCounts } from './events';
import { SessionChangedError, getSessionEpoch } from './http';
import { ApiError } from './errors';
import { keys } from './keys';
import { useOrgSlug } from './org';
import type {
  UserPreferencesPatch,
  ActivityEntry,
  UiTheme,
  UserPreferences,
  AgentInput,
  CreatedInvite,
  CreatedToken,
  Cycle,
  BulkCreateIssuesInput,
  CreateIssueInput,
  GitWorkflowRuleInput,
  CreateRecurringIssueInput,
  UpdateRecurringIssueInput,
  TriageSettingsInput,
  TriageRuleInput,
  InviteInput,
  Issue,
  IssueList,
  MailTestResult,
  NotificationSettings,
  NotificationSettingsInput,
  NotificationTeamSettingsInput,
  Onboarding,
  OnboardingStepId,
  Org,
  Session,
  UpdateOrgInput,
  PlatformSettings,
  PlatformSettingsInput,
  Project,
  RelationType,
  SuggestionKind,
  ChatServiceCreate,
  WebhookCreate,
  WebhookPatch,
  ChatServicePatch,
  PersonalWebhookCreate,
  PersonalWebhookPatch,
  IssueDraftInput,
  PushRelayInput,
  Team,
  TeamAccessInput,
  TokenInput,
  UpdateIssueInput,
  MoveIssueInput,
  WorkflowState,
  Attachment,
  SignupApproveInput,
} from './types';
import type { paths } from './schema';
import { MAX_URL_BYTES, flatRules, type FilterNode } from '../features/issues/advancedFilter';
import { toApiQuery, type IssueFilters, type IssueApiQuery } from '../features/issues/filters';
import { accessGeneration, restoreSnapshot } from './accessGen';

const PAGE = 50;

// ---------- reference data ----------

export function useTeams() {
  const org = useOrgSlug();
  return useQuery({
    queryKey: keys.teams(org),
    queryFn: () =>
      unwrap(client.GET('/api/v1/orgs/{org}/teams', { params: { path: { org } } })).then((r) => r.items),
    staleTime: 60_000,
  });
}

/** The non-archived products (LAUN-64). The whole list, no paging. A failed read leaves the sidebar flat. */
export function useProducts() {
  const org = useOrgSlug();
  return useQuery({
    queryKey: keys.products(org),
    queryFn: () =>
      unwrap(client.GET('/api/v1/orgs/{org}/products', { params: { path: { org } } })).then((r) => r.items),
    staleTime: 60_000,
  });
}

export function useAllStates() {
  const org = useOrgSlug();
  const teams = useTeams();
  const results = useQueries({
    queries: (teams.data ?? []).map((t) => ({
      queryKey: keys.states(org, t.key),
      queryFn: () =>
        unwrap(
          client.GET('/api/v1/orgs/{org}/teams/{team}/states', { params: { path: { org, team: t.key } } }),
        ).then((r) => r.items),
      staleTime: 60_000,
    })),
  });
  // LAUN-169: `results` is a new array every render, so a plain flatMap made a new `states` each time and every
  // memo downstream (the board's groups, its column re-measure) ran again, also mid-drag. Keep the last array
  // while each team's data (structurally shared by react-query) is the same object.
  const parts = results.map((r) => r.data);
  const last = useRef<{ parts: (WorkflowState[] | undefined)[]; states: WorkflowState[] }>({
    parts: [],
    states: [],
  });
  if (last.current.parts.length !== parts.length || last.current.parts.some((p, i) => p !== parts[i])) {
    last.current = { parts, states: parts.flatMap((p) => p ?? []) };
  }
  const states = last.current.states;
  return {
    states,
    isLoading: teams.isLoading || results.some((r) => r.isLoading),
    teams: teams.data ?? NO_TEAMS,
  };
}
const NO_TEAMS: Team[] = [];

export function useTeamStates(team: string | undefined) {
  const org = useOrgSlug();
  return useQuery({
    queryKey: keys.states(org, team ?? ''),
    enabled: !!team,
    queryFn: () =>
      unwrap(
        client.GET('/api/v1/orgs/{org}/teams/{team}/states', { params: { path: { org, team: team! } } }),
      ).then((r) => r.items),
    staleTime: 60_000,
  });
}

/**
 * The labels, each with the server's `issueCount`. With a team key: the org labels plus that team's own,
 * with that team's counts (decisions-T21 #5, #6). Without: every label of every team.
 */
export function useLabels(team?: string, enabled = true) {
  const org = useOrgSlug();
  return useQuery({
    // Under keys.labels(org), so one invalidation reaches every team's list.
    queryKey: [...keys.labels(org), team?.toUpperCase() ?? ''],
    enabled,
    queryFn: () =>
      unwrap(
        client.GET('/api/v1/orgs/{org}/labels', {
          params: { path: { org }, query: team ? { team } : {} },
        }),
      ).then((r) => r.items),
    staleTime: 60_000,
  });
}

/** Follow nextCursor to the end: an imported team can have far more than one page of cycles. */
export async function fetchCycles(org: string, team: string | undefined): Promise<Cycle[]> {
  const items: Cycle[] = [];
  let cursor: string | undefined;
  for (let i = 0; i < 40; i++) {
    const r = await unwrap(
      client.GET('/api/v1/orgs/{org}/cycles', {
        params: { path: { org }, query: { team, limit: 50, cursor } },
      }),
    );
    items.push(...r.items);
    if (!r.nextCursor) break;
    cursor = r.nextCursor;
  }
  return items;
}

/** Cycles of one team (the server's cycle job makes them). Off until the team has cycles enabled. */
export function useCycles(team: string | undefined, enabled: boolean) {
  const org = useOrgSlug();
  return useQuery({
    queryKey: keys.cycles(org, team ?? ''),
    enabled: enabled && !!team,
    queryFn: () => fetchCycles(org, team),
    staleTime: 60_000,
  });
}

/** Projects of one team that are not archived (the create dialog's Project chip and the issue page's Project row). */
export function useProjects(team: string | undefined) {
  const org = useOrgSlug();
  return useQuery({
    queryKey: keys.projects(org, team ?? ''),
    enabled: !!team,
    queryFn: async () => {
      const items: Project[] = [];
      let cursor: string | undefined;
      for (let i = 0; i < 20; i++) {
        const r = await unwrap(
          client.GET('/api/v1/orgs/{org}/projects', {
            params: { path: { org }, query: { team, limit: 50, cursor } },
          }),
        );
        items.push(...r.items);
        if (!r.nextCursor) break;
        cursor = r.nextCursor;
      }
      return items;
    },
    staleTime: 60_000,
  });
}

/**
 * Upload files to an issue that exists (T3b): prepare, PUT the bytes to the store, attach.
 * Returns the files that failed (the same File objects); one failure does not stop the others.
 */
export function useAttachFiles() {
  const org = useOrgSlug();
  return async (
    issue: string,
    files: File[],
    hooks?: {
      onAttached?: (file: File, a: Attachment) => void;
      onFailed?: (file: File, err: unknown) => void;
    },
  ): Promise<File[]> => {
    const failed: File[] = [];
    for (const file of files) {
      try {
        const prep = await unwrap(
          client.POST('/api/v1/orgs/{org}/attachments/prepare', {
            params: { path: { org } },
            body: { filename: file.name, contentType: file.type, sizeBytes: file.size },
          }),
        );
        const put = await fetch(prep.uploadUrl, { method: 'PUT', headers: prep.headers, body: file });
        if (!put.ok) throw new Error('upload failed');
        const made = await unwrap(
          client.POST('/api/v1/orgs/{org}/issues/{issue}/attachments', {
            params: { path: { org, issue } },
            body: { kind: 'file', uploadKey: prep.uploadKey, filename: file.name },
          }),
        );
        hooks?.onAttached?.(file, made);
      } catch (err) {
        failed.push(file);
        hooks?.onFailed?.(file, err);
      }
    }
    return failed;
  };
}

export function useCreateTeam() {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    mutationFn: (input: { key: string; name: string }) =>
      unwrap(client.POST('/api/v1/orgs/{org}/teams', { params: { path: { org } }, body: input })),
    // The sidebar TEAMS list reads the same query, so it shows the new team with no reload.
    onSuccess: () => void qc.invalidateQueries({ queryKey: keys.teams(org) }),
  });
}

/** Rename a team (LAUN-99). The key is fixed. The sidebar, the team page and the tab title read the teams query. */
export function useRenameTeam() {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    mutationFn: ({
      team,
      ...body
    }: {
      team: string;
      name?: string;
      defaultStateId?: string;
      autoCloseParent?: boolean;
      autoCloseChildren?: boolean;
    }) => unwrap(client.PATCH('/api/v1/orgs/{org}/teams/{team}', { params: { path: { org, team } }, body })),
    onSuccess: (saved: Team) =>
      qc.setQueryData<Team[]>(keys.teams(org), (old) => old?.map((t) => (t.id === saved.id ? saved : t))),
    // Product team lists and issue details hold a copy of the team name.
    onSettled: () =>
      Promise.all([
        qc.invalidateQueries({ queryKey: keys.teams(org) }),
        qc.invalidateQueries({ queryKey: keys.products(org) }),
        qc.invalidateQueries({ queryKey: keys.issueDetails(org) }),
      ]),
  });
}

/** The cycle schedule options of a team (LAUN-268, decisions-T70). Only the changed fields are sent. */
export type CycleOptionsPatch = {
  cycleCooldownDays?: number;
  cycleUpcomingCount?: number;
  cycleAutoAdd?: boolean;
  cycleRollover?: boolean;
};

export function useSetTeamCycleOptions() {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    mutationFn: ({ team, ...body }: { team: string } & CycleOptionsPatch) =>
      unwrap(client.PATCH('/api/v1/orgs/{org}/teams/{team}', { params: { path: { org, team } }, body })),
    onSuccess: (saved: Team) =>
      qc.setQueryData<Team[]>(keys.teams(org), (old) => old?.map((t) => (t.id === saved.id ? saved : t))),
    // The job makes the upcoming cycles in the same call: refresh the cycle lists.
    onSettled: () =>
      Promise.all([
        qc.invalidateQueries({ queryKey: keys.teams(org) }),
        qc.invalidateQueries({ queryKey: ['org', org, 'cycles'] }),
      ]),
  });
}

/** Delete a team (LAUN-191). The server refuses (409 team_in_use) while it holds issues. */
export function useDeleteTeam() {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    mutationFn: (team: string) =>
      unwrap(client.DELETE('/api/v1/orgs/{org}/teams/{team}', { params: { path: { org, team } } })),
    onSettled: () =>
      Promise.all([
        qc.invalidateQueries({ queryKey: keys.teams(org) }),
        qc.invalidateQueries({ queryKey: keys.products(org) }),
        qc.invalidateQueries({ queryKey: keys.issues(org) }),
        qc.invalidateQueries({ queryKey: keys.issueDetails(org) }),
        // The team's labels, cycles and project links go with it (LAUN-191).
        qc.invalidateQueries({ queryKey: keys.labels(org) }),
        qc.invalidateQueries({ queryKey: ['org', org, 'cycles'] }),
        qc.invalidateQueries({ queryKey: keys.projectsAll(org) }),
        qc.invalidateQueries({ queryKey: ['org', org, 'projects'] }),
        qc.invalidateQueries({ queryKey: keys.projectDetails(org) }),
      ]),
  });
}

/**
 * Turn a team's cycles on or off (LAUN-3). The switch moves at once and goes back when the server says no.
 * The sidebar's Cycles link reads the same teams query, so it follows the switch.
 */
export function useSetTeamCycles() {
  const qc = useQueryClient();
  const org = useOrgSlug();
  const key = keys.teams(org);
  return useMutation({
    mutationFn: ({ team, enabled }: { team: string; enabled: boolean }) =>
      unwrap(
        client.PATCH('/api/v1/orgs/{org}/teams/{team}', {
          params: { path: { org, team } },
          body: { cyclesEnabled: enabled },
        }),
      ),
    onMutate: async ({ team, enabled }) => {
      await qc.cancelQueries({ queryKey: key });
      const before = qc.getQueryData<Team[]>(key);
      qc.setQueryData<Team[]>(key, (old) =>
        old?.map((t) => (t.key === team ? { ...t, cyclesEnabled: enabled } : t)),
      );
      return { before };
    },
    onError: (_e, { team }, ctx) => {
      // Put back only this team's switch: another switch may have moved since.
      const was = ctx?.before?.find((t) => t.key === team);
      if (was)
        qc.setQueryData<Team[]>(key, (old) =>
          old?.map((t) => (t.key === team ? { ...t, cyclesEnabled: was.cyclesEnabled } : t)),
        );
    },
    // The enable makes the first cycles on the server: refresh the cycle lists as well.
    onSettled: () => {
      void qc.invalidateQueries({ queryKey: key });
      void qc.invalidateQueries({ queryKey: ['org', org, 'cycles'] });
    },
  });
}

/** The unit of the cycle graph and success score of one team (LAUN-307, decisions-T83). Admin scope. */
export function useSetCycleMeasure() {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    mutationFn: ({ team, cycleMeasure }: { team: string; cycleMeasure: Team['cycleMeasure'] }) =>
      unwrap(
        client.PATCH('/api/v1/orgs/{org}/teams/{team}', {
          params: { path: { org, team } },
          body: { cycleMeasure },
        }),
      ),
    onSettled: () => void qc.invalidateQueries({ queryKey: keys.teams(org) }),
  });
}

/**
 * The cycle planning settings of one team (LAUN-363, decisions-T132): the default estimate (null is off), the
 * late-completion grace in hours (0 is off) and the weekend days. Admin scope; only the fields given are sent.
 */
export function useSetCyclePlanning() {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    mutationFn: ({
      team,
      ...body
    }: {
      team: string;
      defaultEstimate?: Team['defaultEstimate'];
      cycleLateHours?: Team['cycleLateHours'];
      cycleWeekendDays?: Team['cycleWeekendDays'];
    }) =>
      unwrap(
        client.PATCH('/api/v1/orgs/{org}/teams/{team}', {
          params: { path: { org, team } },
          body,
        }),
      ),
    onSettled: () => {
      void qc.invalidateQueries({ queryKey: keys.teams(org) });
      void qc.invalidateQueries({ queryKey: ['org', org, 'cycles'] });
    },
  });
}

/**
 * The two team automations (LAUN-257, decisions-T80): null is off. Admin scope. The page refetches the
 * teams after the answer; nothing is guessed first, because the server checks the fixed sets.
 */
export function useSetTeamAutomation() {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    mutationFn: ({
      team,
      autoCloseDays,
      autoArchiveMonths,
    }: {
      team: string;
      autoCloseDays: Team['autoCloseDays'];
      autoArchiveMonths: Team['autoArchiveMonths'];
    }) =>
      unwrap(
        client.PATCH('/api/v1/orgs/{org}/teams/{team}', {
          params: { path: { org, team } },
          body: { autoCloseDays, autoArchiveMonths },
        }),
      ),
    onSettled: () => void qc.invalidateQueries({ queryKey: keys.teams(org) }),
  });
}

/**
 * A read-only UPPER BOUND for the automation warning (LAUN-257): the open-type issues of a team whose
 * `updated_at` is older than the cutoff. A comment or a recent activity row also keeps an issue open on the
 * server, so the real number is at most this. Capped at one page (250): `more` says "250 or more".
 */
export function useAutomationEstimate(
  team: string,
  stateTypes: string,
  cutoff: string | null,
  enabled: boolean,
) {
  const org = useOrgSlug();
  return useQuery({
    queryKey: keys.issueList(org, { estimate: true, team, stateTypes, cutoff }),
    enabled: enabled && !!cutoff,
    staleTime: 0,
    queryFn: () =>
      unwrap(
        client.GET('/api/v1/orgs/{org}/issues', {
          params: {
            path: { org },
            query: { team, stateType: stateTypes, updatedBefore: cutoff!, limit: 250 },
          },
        }),
      ).then((r) => ({ count: r.items.length, more: !!r.nextCursor })),
  });
}

/** The archive view of one team (LAUN-257): archived issues only, newest archive first, title search. */
export function useArchivedIssues(team: string | undefined, text: string) {
  const org = useOrgSlug();
  const t = text.trim();
  return useInfiniteQuery({
    queryKey: keys.issueList(org, { archived: true, team, query: t }),
    enabled: !!team,
    initialPageParam: undefined as string | undefined,
    queryFn: ({ pageParam }) =>
      unwrap(
        client.GET('/api/v1/orgs/{org}/issues', {
          params: {
            path: { org },
            query: {
              team: team!,
              archived: true,
              limit: PAGE,
              cursor: pageParam,
              ...(t ? { query: t } : {}),
            },
          },
        }),
      ),
    getNextPageParam: (last) => last.nextCursor ?? undefined,
  });
}

/** Restore (or archive) one issue. The issue lists and the detail refetch. */
export function useSetIssueArchived() {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    mutationFn: ({ issue, archive }: { issue: string; archive: boolean }) =>
      unwrap(
        archive
          ? client.POST('/api/v1/orgs/{org}/issues/{issue}/archive', { params: { path: { org, issue } } })
          : client.POST('/api/v1/orgs/{org}/issues/{issue}/unarchive', { params: { path: { org, issue } } }),
      ),
    onSettled: () => {
      void qc.invalidateQueries({ queryKey: keys.issues(org) });
      void qc.invalidateQueries({ queryKey: keys.issueDetails(org) });
    },
  });
}

/**
 * The Triage queue of one team (LAUN-281, decisions-T94 #16): issues in a Triage state, newest activity first.
 * `queue` leaves out the caller's active triage snoozes; `snoozed` lists just those.
 */
export function useTriageIssues(team: string | undefined, view: 'queue' | 'snoozed') {
  const org = useOrgSlug();
  return useInfiniteQuery({
    queryKey: keys.issueList(org, { triage: view, team }),
    enabled: !!team,
    initialPageParam: undefined as string | undefined,
    queryFn: ({ pageParam }) =>
      unwrap(
        client.GET('/api/v1/orgs/{org}/issues', {
          params: {
            path: { org },
            query: {
              team: team!,
              stateType: 'triage',
              triageSnoozed: view === 'queue' ? 'hide' : 'only',
              orderBy: 'updatedAt',
              limit: PAGE,
              cursor: pageParam,
            },
          },
        }),
      ),
    getNextPageParam: (last) => last.nextCursor ?? undefined,
  });
}

/** Open Triage issues per team, for the sidebar badge and the page tabs. A refused read is no badge. */
export function useTriageCounts() {
  const org = useOrgSlug();
  return useQuery({
    queryKey: keys.triageCounts(org),
    queryFn: () =>
      unwrap(client.GET('/api/v1/orgs/{org}/triage/counts', { params: { path: { org } } })).then(
        (r) => r.items,
      ),
    staleTime: 30_000,
    retry: false,
  });
}

export interface TriageDecisionInput {
  issue: string;
  action: 'accept' | 'decline' | 'duplicate' | 'undo';
  comment?: string;
  duplicateOf?: string;
  /** duplicate only: what to COPY to the original (decisions-T121). */
  carryOver?: ('comments' | 'attachments' | 'relations' | 'followers')[];
}

/** Accept, decline or mark an issue as a duplicate. The lists, the counts and the detail refetch. */
export function useTriageDecision() {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    mutationFn: ({ issue, ...body }: TriageDecisionInput) =>
      unwrap(
        client.POST('/api/v1/orgs/{org}/issues/{issue}/triage', {
          params: { path: { org, issue } },
          body: {
            action: body.action,
            comment: body.comment || undefined,
            duplicateOf: body.duplicateOf,
            carryOver: body.carryOver?.length ? body.carryOver : undefined,
          },
        }),
      ),
    onSettled: () => {
      void qc.invalidateQueries({ queryKey: keys.issues(org) });
      void qc.invalidateQueries({ queryKey: keys.issueDetails(org) });
    },
  });
}

/**
 * Move one issue to another team (LAUN-256, decisions-T93). The identifier changes, so the lists and every open
 * detail refetch (the `issue.moved` events do the same for other tabs).
 */
export function useMoveIssue() {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    mutationFn: ({ issue, body }: { issue: string; body: MoveIssueInput }) =>
      unwrap(
        client.POST('/api/v1/orgs/{org}/issues/{issue}/move', { params: { path: { org, issue } }, body }),
      ),
    onSettled: () => {
      void qc.invalidateQueries({ queryKey: keys.issues(org) });
      void qc.invalidateQueries({ queryKey: keys.issueDetails(org) });
    },
  });
}

/** Snooze (until a time, or until new activity) or unsnooze (`until` and `untilActivity` absent) for the caller only. */
export function useTriageSnooze() {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    mutationFn: ({
      issue,
      until,
      untilActivity,
      remove,
    }: {
      issue: string;
      until?: string;
      untilActivity?: boolean;
      remove?: boolean;
    }) =>
      remove
        ? unwrap(
            client.DELETE('/api/v1/orgs/{org}/issues/{issue}/triage/snooze', {
              params: { path: { org, issue } },
            }),
          )
        : unwrap(
            client.PUT('/api/v1/orgs/{org}/issues/{issue}/triage/snooze', {
              params: { path: { org, issue } },
              body: { until, untilActivity },
            }),
          ),
    // A snooze emits no event, so this tab refreshes itself (no other tab needs to: it is a private row).
    onSettled: () => void qc.invalidateQueries({ queryKey: keys.issues(org) }),
  });
}

/** Move several issues to one team: one request, one result per issue (`status` moved, unchanged or failed). */
export function useBulkMoveIssues() {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    mutationFn: (body: { issues: string[]; team: string }) =>
      unwrap(client.POST('/api/v1/orgs/{org}/issues/bulk-move', { params: { path: { org } }, body })),
    onSettled: () => {
      void qc.invalidateQueries({ queryKey: keys.issues(org) });
      void qc.invalidateQueries({ queryKey: keys.issueDetails(org) });
    },
  });
}

/** One project by id: names the project of an issue when the list above does not hold it (archived). */
export function useProject(id: string | null | undefined, enabled = true) {
  const org = useOrgSlug();
  return useQuery({
    queryKey: keys.project(org, id ?? ''),
    enabled: !!id && enabled,
    queryFn: () =>
      unwrap(
        client.GET('/api/v1/orgs/{org}/projects/{project}', { params: { path: { org, project: id! } } }),
      ),
    staleTime: 60_000,
  });
}

/** The active members; shared by useMembers and a fresh read after a change (the approval, LAUN-228). */
export const membersQuery = (org: string) => ({
  queryKey: keys.members(org),
  queryFn: () =>
    unwrap(client.GET('/api/v1/orgs/{org}/users', { params: { path: { org } } })).then((r) =>
      r.items.filter((m) => m.deactivatedAt === null),
    ),
  staleTime: 60_000,
});

export function useMembers() {
  const org = useOrgSlug();
  return useQuery(membersQuery(org));
}

/**
 * Set a member's team access (decisions-T20 #48, LAUN-227). `dryRun` writes nothing and answers the counts. A real
 * change refetches the members and, when it cleared assignees, the issues.
 */
export function useSetTeamAccess() {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    mutationFn: ({ user, body, dryRun }: { user: string; body: TeamAccessInput; dryRun: boolean }) =>
      unwrap(
        client.PUT('/api/v1/orgs/{org}/users/{user}/team-access', {
          params: { path: { org, user }, query: dryRun ? { dryRun: true } : {} },
          body,
        }),
      ),
    // A 404: the person left the org. The list is refreshed so the row goes.
    onError: (err) => {
      if (err instanceof ApiError && err.status === 404)
        void qc.invalidateQueries({ queryKey: keys.members(org) });
    },
    onSuccess: (r) => {
      if (r.dryRun) return;
      void qc.invalidateQueries({ queryKey: keys.members(org) });
      if (r.unassigned > 0) {
        void qc.invalidateQueries({ queryKey: keys.issues(org) });
        void qc.invalidateQueries({ queryKey: keys.issueDetails(org) });
      }
    },
  });
}

/** Agent users. The 201 body is the new member; the member list is refetched. */
export function useCreateAgent() {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    mutationFn: (input: AgentInput) =>
      unwrap(client.POST('/api/v1/orgs/{org}/agents', { params: { path: { org } }, body: input })),
    onSuccess: () => void qc.invalidateQueries({ queryKey: keys.members(org) }),
  });
}

/**
 * Delete an agent (decisions-T47). No event is emitted, so the page refetches what the agent's removal changes:
 * the member list, the tokens, and the issue, comment and project data that showed it as author or assignee.
 */
export function useDeleteAgent() {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    mutationFn: (user: string) =>
      unwrap(client.DELETE('/api/v1/orgs/{org}/agents/{user}', { params: { path: { org, user } } })),
    onSettled: () =>
      Promise.all([
        qc.invalidateQueries({ queryKey: keys.members(org) }),
        qc.invalidateQueries({ queryKey: keys.tokens(org) }),
        qc.invalidateQueries({ queryKey: keys.issues(org) }),
        qc.invalidateQueries({ queryKey: keys.issueDetails(org) }),
        qc.invalidateQueries({ queryKey: keys.commentsAll(org) }),
        qc.invalidateQueries({ queryKey: keys.inboxAll(org) }),
        qc.invalidateQueries({ queryKey: keys.projectsAll(org) }),
        qc.invalidateQueries({ queryKey: ['org', org, 'projects'] }),
        qc.invalidateQueries({ queryKey: keys.projectDetails(org) }),
      ]),
  });
}

/**
 * Remove a member from the org (decisions-T54, LAUN-332). The server answers 204 and emits nothing, so refetch what
 * showed the person: the member list, the tokens, and the issue, comment and project data that named them.
 */
export function useRemoveMember() {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    mutationFn: (user: string) =>
      unwrap(client.DELETE('/api/v1/orgs/{org}/users/{user}', { params: { path: { org, user } } })),
    onSettled: () =>
      Promise.all([
        qc.invalidateQueries({ queryKey: keys.members(org) }),
        qc.invalidateQueries({ queryKey: keys.tokens(org) }),
        qc.invalidateQueries({ queryKey: keys.issues(org) }),
        qc.invalidateQueries({ queryKey: keys.issueDetails(org) }),
        qc.invalidateQueries({ queryKey: keys.commentsAll(org) }),
        qc.invalidateQueries({ queryKey: keys.inboxAll(org) }),
        qc.invalidateQueries({ queryKey: keys.projectsAll(org) }),
        qc.invalidateQueries({ queryKey: ['org', org, 'projects'] }),
        qc.invalidateQueries({ queryKey: keys.projectDetails(org) }),
      ]),
  });
}

// ---------- API tokens (admin scope) ----------

/** Tokens pinned to the org. The list never holds a secret. */
export function useTokens() {
  const org = useOrgSlug();
  return useQuery({
    queryKey: keys.tokens(org),
    queryFn: () =>
      unwrap(client.GET('/api/v1/orgs/{org}/tokens', { params: { path: { org } } })).then((r) => r.items),
    staleTime: 30_000,
  });
}

/**
 * Make a token. This is a plain function, NOT useMutation: a mutation keeps its result in the query
 * client's mutation cache for minutes, and the result holds the secret. The caller keeps the secret in
 * component state only.
 */
export function useCreateToken() {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return async (input: TokenInput): Promise<CreatedToken> => {
    const created = await unwrap(
      client.POST('/api/v1/orgs/{org}/tokens', { params: { path: { org } }, body: input }),
    );
    void qc.invalidateQueries({ queryKey: keys.tokens(org) });
    return created;
  };
}

export function useRevokeToken() {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    mutationFn: (id: string) =>
      unwrap(client.DELETE('/api/v1/orgs/{org}/tokens/{token}', { params: { path: { org, token: id } } })),
    onSuccess: () => void qc.invalidateQueries({ queryKey: keys.tokens(org) }),
  });
}

// ---------- my own login sessions (LAUN-160, LAUN-130) ----------

/** The caller's live login sessions. The list holds no token value. An agent token gets 403. */
export function useMySessions() {
  return useQuery({
    queryKey: keys.mySessions,
    queryFn: () => unwrap(client.GET('/api/v1/me/sessions')).then((r) => r.items),
    staleTime: 0,
    retry: false,
  });
}

/** Revoke one session. The list is refetched after the answer, success or failure (a 404 means it is gone). */
export function useRevokeMySession() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (id: string) =>
      unwrap(client.DELETE('/api/v1/me/sessions/{id}', { params: { path: { id } } })),
    onSettled: () => void qc.invalidateQueries({ queryKey: keys.mySessions }),
  });
}

/** Log out everywhere else. Resolves to the number revoked (it can exceed the rows shown). */
export function useRevokeOtherSessions() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: () => unwrap(client.POST('/api/v1/me/sessions/revoke-others')).then((r) => r.revoked),
    onSettled: () => void qc.invalidateQueries({ queryKey: keys.mySessions }),
  });
}

// ---------- change my login email, leave an org (LAUN-298, decisions-T88) ----------

/** The caller's open change of login email. An agent token or a PAT gets 403. */
export function useMyEmailChange() {
  return useQuery({
    queryKey: keys.myEmailChange,
    queryFn: () => unwrap(client.GET('/api/v1/me/email-change')),
    staleTime: 0,
    retry: false,
  });
}

/** Start a change. The answer is the same for every address (no oracle), so it says nothing about the address. */
export function useRequestEmailChange() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (email: string) => unwrap(client.POST('/api/v1/me/email-change', { body: { email } })),
    onSettled: () => void qc.invalidateQueries({ queryKey: keys.myEmailChange }),
  });
}

/** Enter the code from the new address. `applied` means the login email changed now. */
export function useConfirmEmailChange() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (code: string) => unwrap(client.POST('/api/v1/me/email-change/confirm', { body: { code } })),
    onSettled: () => {
      void qc.invalidateQueries({ queryKey: keys.myEmailChange });
      void qc.invalidateQueries({ queryKey: keys.session });
      void qc.invalidateQueries({ queryKey: keys.mySessions });
    },
  });
}

export function useResendEmailChangeLink() {
  return useMutation({
    mutationFn: () => unwrap(client.POST('/api/v1/me/email-change/resend')),
  });
}

export function useCancelEmailChange() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: () => unwrap(client.DELETE('/api/v1/me/email-change')),
    onSettled: () => void qc.invalidateQueries({ queryKey: keys.myEmailChange }),
  });
}

/** The public old-address link: approve or cancel. The token is the credential and is sent only in the body. */
export function decideEmailChange(token: string, action: 'show' | 'approve' | 'cancel') {
  return unwrap(client.POST('/api/v1/email-change/old-address', { body: { token, action } }));
}

/** Leave the current org. The person is then sent to another org (the session is refetched first). */
export function useLeaveOrg() {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    mutationFn: () => unwrap(client.POST('/api/v1/orgs/{org}/leave', { params: { path: { org } } })),
    onSuccess: async () => {
      await qc.invalidateQueries({ queryKey: keys.session });
    },
  });
}

// ---------- my display preferences (LAUN-235, decisions-T42) ----------

/**
 * The caller's theme. Read once per page load (it changes only through this app); an agent token gets 403
 * and the app then stays on the look the browser remembered.
 */
export function useMyPreferences(enabled = true) {
  return useQuery({
    queryKey: keys.myPreferences,
    queryFn: () => unwrap(client.GET('/api/v1/me/preferences')),
    staleTime: Infinity,
    retry: false,
    enabled,
  });
}

/**
 * The theme writes of this page load (LAUN-235 review). `latest` numbers the choices in click order; `confirmed`
 * is the last value the server accepted (undefined: none yet, the server value of the GET is used).
 */
const themeWrites: { latest: number; floor: number; confirmed: UiTheme | undefined } = {
  latest: 0,
  floor: 0,
  confirmed: undefined,
};

/**
 * Forget the theme writes (sign-out: the next person starts clean). `latest` keeps rising across resets and
 * `floor` marks the last reset: an answer to a write made at or before it (a PUT still in flight at sign-out) is
 * ignored, so it cannot set `confirmed` to the previous person's theme (LAUN-242).
 */
export function resetThemeWrites(): void {
  themeWrites.floor = themeWrites.latest;
  themeWrites.confirmed = undefined;
}

/** The last theme the server accepted in this page load (undefined: none yet). For tests and ThemeSync. */
export function confirmedTheme(): UiTheme | undefined {
  return themeWrites.confirmed;
}

/**
 * Another tab of this browser chose a theme (a `storage` event): this tab's cached value and its confirmed
 * value follow, so a failed save here goes back to what the other tab chose, not to a stale value (LAUN-242).
 */
export function adoptOtherTabTheme(qc: QueryClient, theme: UiTheme): void {
  if (qc.getQueryData<UserPreferences>(keys.myPreferences) === undefined) return; // not loaded: the GET answers
  themeWrites.confirmed = theme;
  // A spread, not `{ theme }`: the other fields (the What's new mark, the account preferences) must survive.
  qc.setQueryData<UserPreferences>(keys.myPreferences, (old) => withPrefs(old, { theme }));
}

interface ThemeWrite {
  theme: UiTheme;
  seq: number;
  /** Called when THIS write is the latest and fails: the theme shown goes back to the last confirmed one. */
  onFailed?: (back: UiTheme) => void;
}

/**
 * Store the theme. Optimistic: the cached value (which ThemeSync shows) changes at once. The writes run one after
 * another (`scope`), so the server ends on the last choice. Only the answer to the LATEST choice changes what is
 * shown: an older write's success only records the confirmed value, an older write's failure is dropped (a newer
 * choice replaced it). When the latest write fails, the theme goes back to the last value the server accepted.
 */
export function useSetMyTheme() {
  const qc = useQueryClient();
  const m = useMutation({
    scope: { id: 'my-preferences' },
    mutationFn: ({ theme }: ThemeWrite) => unwrap(client.PUT('/api/v1/me/preferences', { body: { theme } })),
    onSuccess: (stored, { seq }) => {
      if (seq <= themeWrites.floor) return; // made before a sign-out
      themeWrites.confirmed = stored.theme;
      // Merge the theme only: the answer may predate a newer What's new mark that the cache already holds.
      if (seq === themeWrites.latest) {
        qc.setQueryData<UserPreferences>(keys.myPreferences, (old) =>
          withPrefs(old, { theme: stored.theme }),
        );
      }
    },
    onError: (_e, { seq, onFailed }) => {
      if (seq <= themeWrites.floor || seq !== themeWrites.latest || themeWrites.confirmed === undefined)
        return;
      const back = themeWrites.confirmed;
      qc.setQueryData<UserPreferences>(keys.myPreferences, (old) => withPrefs(old, { theme: back }));
      onFailed?.(back);
    },
  });
  const { mutate } = m;
  const choose = useCallback(
    (theme: UiTheme, shown: UiTheme, onFailed?: (back: UiTheme) => void) => {
      if (themeWrites.confirmed === undefined) {
        themeWrites.confirmed = qc.getQueryData<UserPreferences>(keys.myPreferences)?.theme ?? shown;
      }
      const seq = ++themeWrites.latest;
      void qc.cancelQueries({ queryKey: keys.myPreferences });
      qc.setQueryData<UserPreferences>(keys.myPreferences, (old) => withPrefs(old, { theme }));
      mutate({ theme, seq, onFailed });
    },
    [qc, mutate],
  );
  return { choose, isPending: m.isPending };
}

/**
 * LAUN-213 (decisions-T52-whats-new.md): remember the newest What's new entry the person has seen. Optimistic, so
 * the dot clears at once; a failed write puts the old mark back. Runs in the preference queue, after any theme write.
 */
export function useMarkWhatsNewSeen() {
  const qc = useQueryClient();
  return useMutation({
    scope: { id: 'my-preferences' },
    mutationFn: (id: string) => unwrap(client.PUT('/api/v1/me/preferences', { body: { whatsNewSeen: id } })),
    onMutate: async (id) => {
      await qc.cancelQueries({ queryKey: keys.myPreferences });
      const prev = qc.getQueryData<UserPreferences>(keys.myPreferences)?.whatsNewSeen;
      qc.setQueryData<UserPreferences>(keys.myPreferences, (old) => withPrefs(old, { whatsNewSeen: id }));
      return { prev };
    },
    onSuccess: (stored) => {
      qc.setQueryData<UserPreferences>(keys.myPreferences, (old) =>
        withPrefs(old, { whatsNewSeen: stored.whatsNewSeen }),
      );
    },
    // Roll back the mark only: a theme chosen meanwhile stays.
    onError: (_e, _id, ctx) => {
      qc.setQueryData<UserPreferences>(keys.myPreferences, (old) =>
        withPrefs(old, { whatsNewSeen: ctx?.prev }),
      );
    },
  });
}

/** The caller's preferences with every missing field at its default (the GET pending or failed: the defaults). */
export function useMyPrefs(): UserPreferences {
  const data = useMyPreferences().data;
  return useMemo(() => withPrefs(data), [data]);
}

/**
 * LAUN-297 (decisions-T65-account-preferences.md): change account preferences (any fields of the PUT except the
 * theme and the What's new mark, which have their own hooks). Optimistic: the cached value changes at once, so the
 * setting applies at once; a failed write puts back ONLY the fields this write changed. Runs in the preference queue.
 */
export function useSetMyPrefs() {
  const qc = useQueryClient();
  return useMutation({
    mutationKey: ['my-prefs'],
    scope: { id: 'my-preferences' },
    mutationFn: (patch: UserPreferencesPatch) =>
      unwrap(client.PUT('/api/v1/me/preferences', { body: patch })),
    onMutate: async (patch) => {
      await qc.cancelQueries({ queryKey: keys.myPreferences });
      const old = withPrefs(qc.getQueryData<UserPreferences>(keys.myPreferences));
      const prev: Record<string, unknown> = {};
      for (const k of Object.keys(patch)) prev[k] = old[k as keyof UserPreferences];
      qc.setQueryData<UserPreferences>(keys.myPreferences, (o) => withPrefs(o, patch));
      return { prev };
    },
    // The answer is the truth, but only when no other write of this kind is queued behind this one (its optimistic
    // value would be undone), and never for the theme or the What's new mark, which have their own writers.
    onSuccess: (stored) => {
      if (qc.isMutating({ mutationKey: ['my-prefs'] }) > 1) return;
      const { theme: _t, whatsNewSeen: _w, ...rest } = stored;
      qc.setQueryData<UserPreferences>(keys.myPreferences, (o) => withPrefs(o, rest));
    },
    // Put a field back only while the cache still holds THIS write's value: a queued write B that changed it
    // meanwhile keeps its value (LAUN-297 review).
    onError: (_e, patch, ctx) => {
      if (!ctx) return;
      qc.setQueryData<UserPreferences>(keys.myPreferences, (o) => {
        const cur = withPrefs(o);
        const back: Record<string, unknown> = {};
        for (const k of Object.keys(patch)) {
          if (cur[k as keyof UserPreferences] === patch[k as keyof UserPreferencesPatch])
            back[k] = ctx.prev[k];
        }
        return withPrefs(o, back as Partial<UserPreferences>);
      });
    },
  });
}

// ---------- platform settings (platform admin) ----------

/** The platform settings. The body never holds a secret (only `postmarkTokenSet` and `smtpPasswordSet`). */
export function usePlatformSettings(enabled = true) {
  return useQuery({
    queryKey: keys.platform,
    enabled,
    queryFn: () => unwrap(client.GET('/api/v1/platform/settings')),
    staleTime: 60_000,
    // A refetch on focus would remount the form and drop what the person typed.
    refetchOnWindowFocus: false,
  });
}

/**
 * Save the platform settings. This is a plain function, NOT useMutation: the request body holds the
 * Postmark token and the SMTP password, and a mutation keeps its variables in the mutation cache. The
 * reply holds no secret, so it may go in the query cache.
 */
export function useSavePlatformSettings() {
  const qc = useQueryClient();
  return async (input: PlatformSettingsInput): Promise<PlatformSettings> => {
    const saved = await unwrap(client.PUT('/api/v1/platform/settings', { body: input }));
    qc.setQueryData(keys.platform, saved);
    void qc.invalidateQueries({ queryKey: keys.platform });
    return saved;
  };
}

/** Send the test email to the signed-in person. A plain function too: the page keeps the outcome in state. */
export function useTestPlatformMail() {
  return (): Promise<MailTestResult> => unwrap(client.POST('/api/v1/platform/mail/test'));
}

// ---------- saved new-issue drafts (LAUN-266, decisions-T62) ----------

/** The caller's saved drafts, newest save first. Humans only (an agent token gets 403). */
export function useIssueDrafts() {
  const org = useOrgSlug();
  return useQuery({
    queryKey: keys.issueDrafts(org),
    queryFn: () =>
      unwrap(client.GET('/api/v1/orgs/{org}/me/drafts', { params: { path: { org } } })).then((r) => r.items),
    staleTime: 30_000,
    retry: false,
  });
}

/**
 * Save and delete one draft. Plain functions: the dialog calls them on its own timer and ignores a failure
 * (the local copy stays), so there is no mutation state to show. Each refreshes the list.
 */
export function useIssueDraftApi() {
  const org = useOrgSlug();
  const qc = useQueryClient();
  return useMemo(
    () => ({
      save: async (id: string, body: IssueDraftInput, opts?: { keepalive?: boolean }) => {
        const saved = await unwrap(
          client.PUT('/api/v1/orgs/{org}/me/drafts/{draft}', {
            params: { path: { org, draft: id } },
            body,
            ...(opts?.keepalive ? { keepalive: true } : {}),
          }),
        );
        void qc.invalidateQueries({ queryKey: keys.issueDrafts(org) });
        return saved;
      },
      /** The saved drafts, from the cache when it is under 5 s old (the dialog checks a local draft against it). */
      list: () =>
        qc.fetchQuery({
          queryKey: keys.issueDrafts(org),
          queryFn: () =>
            unwrap(client.GET('/api/v1/orgs/{org}/me/drafts', { params: { path: { org } } })).then(
              (r) => r.items,
            ),
          staleTime: 5_000,
        }),
      remove: async (id: string) => {
        await unwrap(
          client.DELETE('/api/v1/orgs/{org}/me/drafts/{draft}', { params: { path: { org, draft: id } } }),
        );
        void qc.invalidateQueries({ queryKey: keys.issueDrafts(org) });
      },
    }),
    [org, qc],
  );
}

// ---------- saved comment drafts (LAUN-351, decisions-T113) ----------

const listCommentDrafts = (org: string) =>
  unwrap(client.GET('/api/v1/orgs/{org}/me/comment-drafts', { params: { path: { org } } })).then(
    (r) => r.items,
  );

/** The caller's saved comment drafts, one per issue, newest save first. Humans only. */
export function useCommentDrafts() {
  const org = useOrgSlug();
  return useQuery({
    queryKey: keys.commentDrafts(org),
    queryFn: () => listCommentDrafts(org),
    staleTime: 30_000,
    retry: false,
  });
}

/** Save, read and delete the draft of one issue (the key is the identifier). Plain functions, like the issue draft ones. */
export function useCommentDraftApi() {
  const org = useOrgSlug();
  const qc = useQueryClient();
  return useMemo(
    () => ({
      save: async (issue: string, body: { body: string }, opts?: { keepalive?: boolean }) => {
        const saved = await unwrap(
          client.PUT('/api/v1/orgs/{org}/me/comment-drafts/{issue}', {
            params: { path: { org, issue } },
            body,
            ...(opts?.keepalive ? { keepalive: true } : {}),
          }),
        );
        void qc.invalidateQueries({ queryKey: keys.commentDrafts(org) });
        return saved;
      },
      list: () =>
        qc.fetchQuery({
          queryKey: keys.commentDrafts(org),
          queryFn: () => listCommentDrafts(org),
          staleTime: 5_000,
        }),
      remove: async (issue: string) => {
        await unwrap(
          client.DELETE('/api/v1/orgs/{org}/me/comment-drafts/{issue}', { params: { path: { org, issue } } }),
        );
        void qc.invalidateQueries({ queryKey: keys.commentDrafts(org) });
      },
    }),
    [org, qc],
  );
}

// ---------- the Reviews page (LAUN-309, decisions-T57) ----------

export type ReviewRole = 'reviewer' | 'author';
export type ReviewState = 'opened' | 'merged' | 'closed';

/** The change requests that wait for the caller. `team` is a team key; '' is every team. */
export function useReviews(role: ReviewRole, state: ReviewState, team: string) {
  const org = useOrgSlug();
  return useQuery({
    queryKey: keys.reviews(org, role, state, team),
    queryFn: () =>
      unwrap(
        client.GET('/api/v1/orgs/{org}/me/reviews', {
          params: { path: { org }, query: { role, state, ...(team ? { team } : {}) } },
        }),
      ),
    staleTime: 0,
    retry: false,
  });
}

// ---------- connected accounts (LAUN-199, decisions-T34) ----------

/** The org's git connections with the caller's handle on each. An agent token gets 403. */
export function useGitAccounts() {
  const org = useOrgSlug();
  return useQuery({
    queryKey: keys.gitAccounts(org),
    queryFn: () =>
      unwrap(client.GET('/api/v1/orgs/{org}/me/git-accounts', { params: { path: { org } } })).then(
        (r) => r.items,
      ),
    staleTime: 0,
    retry: false,
  });
}

function useRefreshGitLinks() {
  const qc = useQueryClient();
  const org = useOrgSlug();
  // A link changes who the Changes block shows, so the issue details are refreshed too.
  return () =>
    Promise.all([
      qc.invalidateQueries({ queryKey: keys.gitAccounts(org) }),
      qc.invalidateQueries({ queryKey: keys.gitIdentities(org) }),
      qc.invalidateQueries({ queryKey: keys.issueDetails(org) }),
    ]);
}

/** Link or change the handle on one connection. */
export function useSaveGitAccount() {
  const org = useOrgSlug();
  const refresh = useRefreshGitLinks();
  return useMutation({
    mutationFn: (v: { integrationId: string; handle: string }) =>
      unwrap(
        client.PUT('/api/v1/orgs/{org}/me/git-accounts/{integration}', {
          params: { path: { org, integration: v.integrationId } },
          body: { handle: v.handle },
        }),
      ),
    onSuccess: () => void refresh(),
  });
}

/** Remove the caller's handle on one connection. */
export function useRemoveGitAccount() {
  const org = useOrgSlug();
  const refresh = useRefreshGitLinks();
  return useMutation({
    mutationFn: (integrationId: string) =>
      unwrap(
        client.DELETE('/api/v1/orgs/{org}/me/git-accounts/{integration}', {
          params: { path: { org, integration: integrationId } },
        }),
      ),
    onSettled: () => void refresh(),
  });
}

/** Every member's link in the org (org admin). */
export function useGitIdentities(enabled: boolean) {
  const org = useOrgSlug();
  return useQuery({
    queryKey: keys.gitIdentities(org),
    queryFn: () =>
      unwrap(client.GET('/api/v1/orgs/{org}/git-identities', { params: { path: { org } } })).then(
        (r) => r.items,
      ),
    enabled,
    staleTime: 0,
    retry: false,
  });
}

/** An admin removes one link. */
export function useRemoveGitIdentity() {
  const org = useOrgSlug();
  const refresh = useRefreshGitLinks();
  return useMutation({
    mutationFn: (identity: string) =>
      unwrap(
        client.DELETE('/api/v1/orgs/{org}/git-identities/{identity}', {
          params: { path: { org, identity } },
        }),
      ),
    onSettled: () => void refresh(),
  });
}

// ---------- agent guidance (LAUN-200, decisions-T31) ----------

/** Every guidance entry of the org: the org-wide one first, then the teams'. */
export function useAgentGuidance() {
  const org = useOrgSlug();
  return useQuery({
    queryKey: keys.agentGuidance(org),
    queryFn: () => unwrap(client.GET('/api/v1/orgs/{org}/agent-guidance', { params: { path: { org } } })),
    staleTime: 30_000,
    refetchOnWindowFocus: false, // a refetch would not reset an editor, but there is no need
  });
}

/** Write one entry. `team` null is the org-wide text. */
export function useSaveAgentGuidance() {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    mutationFn: (input: { team: string | null; text: string }) =>
      unwrap(client.PUT('/api/v1/orgs/{org}/agent-guidance', { params: { path: { org } }, body: input })),
    onSuccess: () => qc.invalidateQueries({ queryKey: keys.agentGuidance(org) }),
  });
}

/** Remove one entry. `team` null is the org-wide text. */
export function useClearAgentGuidance() {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    mutationFn: (team: string | null) =>
      unwrap(
        client.DELETE('/api/v1/orgs/{org}/agent-guidance', {
          params: { path: { org }, query: team ? { team } : {} },
        }),
      ),
    onSuccess: () => qc.invalidateQueries({ queryKey: keys.agentGuidance(org) }),
  });
}

// ---------- git workflow rules (LAUN-244, decisions-T44) ----------

/** One team's git workflow: one rule per event, built-in or custom. */
export function useGitWorkflow(team: string) {
  const org = useOrgSlug();
  return useQuery({
    queryKey: keys.gitWorkflow(org, team),
    queryFn: () =>
      unwrap(client.GET('/api/v1/orgs/{org}/teams/{team}/git-workflow', { params: { path: { org, team } } })),
    staleTime: 30_000,
    refetchOnWindowFocus: false,
  });
}

/** Replace one team's custom rules. An empty list resets every event to its built-in move. */
export function useSaveGitWorkflow(team: string) {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    mutationFn: (rules: GitWorkflowRuleInput[]) =>
      unwrap(
        client.PUT('/api/v1/orgs/{org}/teams/{team}/git-workflow', {
          params: { path: { org, team } },
          body: { rules },
        }),
      ),
    onSuccess: (wf) => qc.setQueryData(keys.gitWorkflow(org, team), wf),
  });
}

// ---------- Triage settings (LAUN-283, decisions-T106) ----------

/** One team's Triage settings: the switch, the required priority, the mode, the rotation and who is on duty. */
export function useTriageSettings(team: string, enabled = true) {
  const org = useOrgSlug();
  return useQuery({
    queryKey: keys.triage(org, team),
    enabled,
    queryFn: () =>
      unwrap(client.GET('/api/v1/orgs/{org}/teams/{team}/triage', { params: { path: { org, team } } })),
    staleTime: 30_000,
    refetchOnWindowFocus: false,
  });
}

/** Change a team's Triage settings (admin scope). The teams refetch: they carry the two flags. */
export function useSetTriageSettings(team: string) {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    mutationFn: (body: TriageSettingsInput) =>
      unwrap(client.PUT('/api/v1/orgs/{org}/teams/{team}/triage', { params: { path: { org, team } }, body })),
    onSuccess: (t) => {
      qc.setQueryData(keys.triage(org, team), t);
      void qc.invalidateQueries({ queryKey: keys.teams(org) });
    },
  });
}

// ---------- triage rules (LAUN-282, decisions-T105) ----------

/** One team's ordered triage rules. */
export function useTriageRules(team: string) {
  const org = useOrgSlug();
  return useQuery({
    queryKey: keys.triageRules(org, team),
    queryFn: () =>
      unwrap(client.GET('/api/v1/orgs/{org}/teams/{team}/triage-rules', { params: { path: { org, team } } })),
    staleTime: 30_000,
    refetchOnWindowFocus: false,
  });
}

/** Replace one team's whole rule list. */
export function useSaveTriageRules(team: string) {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    mutationFn: ({ rules, mode }: { rules: TriageRuleInput[]; mode: 'first' | 'all' }) =>
      unwrap(
        client.PUT('/api/v1/orgs/{org}/teams/{team}/triage-rules', {
          params: { path: { org, team } },
          body: { rules, mode },
        }),
      ),
    onSuccess: (out) => qc.setQueryData(keys.triageRules(org, team), out),
  });
}

/** The dry run: which rule an issue of the team would meet, and what it would change. Writes nothing. */
export function usePreviewTriageRules(team: string) {
  const org = useOrgSlug();
  return useMutation({
    mutationFn: (issue: string) =>
      unwrap(
        client.POST('/api/v1/orgs/{org}/teams/{team}/triage-rules/preview', {
          params: { path: { org, team } },
          body: { issue },
        }),
      ),
  });
}

// ---------- recurring issues (LAUN-263, decisions-T103) ----------

/** One team's recurring issue schedules. */
export function useRecurringIssues(team: string) {
  const org = useOrgSlug();
  return useQuery({
    queryKey: keys.recurringIssues(org, team),
    queryFn: async () =>
      (
        await unwrap(
          client.GET('/api/v1/orgs/{org}/teams/{team}/recurring-issues', { params: { path: { org, team } } }),
        )
      ).items,
    staleTime: 30_000,
    refetchOnWindowFocus: false,
  });
}

export function useCreateRecurringIssue(team: string) {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    mutationFn: (body: CreateRecurringIssueInput) =>
      unwrap(
        client.POST('/api/v1/orgs/{org}/teams/{team}/recurring-issues', {
          params: { path: { org, team } },
          body,
        }),
      ),
    onSettled: () => void qc.invalidateQueries({ queryKey: keys.recurringIssues(org, team) }),
  });
}

export function useUpdateRecurringIssue(team: string) {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    mutationFn: ({ id, body }: { id: string; body: UpdateRecurringIssueInput }) =>
      unwrap(
        client.PATCH('/api/v1/orgs/{org}/teams/{team}/recurring-issues/{recurring}', {
          params: { path: { org, team, recurring: id } },
          body,
        }),
      ),
    onSettled: () => void qc.invalidateQueries({ queryKey: keys.recurringIssues(org, team) }),
  });
}

export function useDeleteRecurringIssue(team: string) {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    mutationFn: (id: string) =>
      unwrap(
        client.DELETE('/api/v1/orgs/{org}/teams/{team}/recurring-issues/{recurring}', {
          params: { path: { org, team, recurring: id } },
        }),
      ),
    onSettled: () => void qc.invalidateQueries({ queryKey: keys.recurringIssues(org, team) }),
  });
}

// ---------- the org's chat services (LAUN-204, decisions-T36) ----------

/** The services as the server says them: the host, never the webhook URL (admin only). */
export function useChatServices() {
  const org = useOrgSlug();
  return useQuery({
    queryKey: keys.chat(org),
    queryFn: () => unwrap(client.GET('/api/v1/orgs/{org}/chat-services', { params: { path: { org } } })),
    staleTime: 30_000,
    refetchOnWindowFocus: false,
  });
}

/** Add a service. The URL goes in the body once and is never read back. */
export function useCreateChatService() {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    mutationFn: (input: ChatServiceCreate) =>
      unwrap(client.POST('/api/v1/orgs/{org}/chat-services', { params: { path: { org } }, body: input })),
    onSuccess: () => qc.invalidateQueries({ queryKey: keys.chat(org) }),
  });
}

/** Change a service. An absent field keeps its value; `webhookUrl` replaces the stored URL. */
export function useUpdateChatService() {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    mutationFn: (v: { id: string; patch: ChatServicePatch }) =>
      unwrap(
        client.PATCH('/api/v1/orgs/{org}/chat-services/{service}', {
          params: { path: { org, service: v.id } },
          body: v.patch,
        }),
      ),
    onSuccess: () => qc.invalidateQueries({ queryKey: keys.chat(org) }),
  });
}

/** Remove a service and its posts. */
export function useRemoveChatService() {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    mutationFn: (id: string) =>
      unwrap(
        client.DELETE('/api/v1/orgs/{org}/chat-services/{service}', {
          params: { path: { org, service: id } },
        }),
      ),
    onSuccess: () => qc.invalidateQueries({ queryKey: keys.chat(org) }),
  });
}

/** Post the fixed test message. The outcome (lastOkAt, lastError) is on the service, so the list is read again. */
export function useTestChatService() {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    mutationFn: (id: string) =>
      unwrap(
        client.POST('/api/v1/orgs/{org}/chat-services/{service}/test', {
          params: { path: { org, service: id } },
        }),
      ),
    onSettled: () => qc.invalidateQueries({ queryKey: keys.chat(org) }),
  });
}

// ---------- the org's outbound webhooks (LAUN-312, decisions-T90) ----------

/** The org's webhooks as the server says it (admin only): the host, never the URL or a secret. */
export function useWebhooks() {
  const org = useOrgSlug();
  return useQuery({
    queryKey: keys.webhooks(org),
    queryFn: () => unwrap(client.GET('/api/v1/orgs/{org}/webhooks', { params: { path: { org } } })),
  });
}

/** Add a webhook. The answer holds the signing secret, once: the caller shows it and drops it. */
export function useCreateWebhook() {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    gcTime: 0, // the answer holds the signing secret: do not keep it in the mutation cache
    mutationFn: (input: WebhookCreate) =>
      unwrap(client.POST('/api/v1/orgs/{org}/webhooks', { params: { path: { org } }, body: input })),
    onSuccess: () => qc.invalidateQueries({ queryKey: keys.webhooks(org) }),
  });
}

export function useUpdateWebhook() {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    mutationFn: (v: { id: string; patch: WebhookPatch }) =>
      unwrap(
        client.PATCH('/api/v1/orgs/{org}/webhooks/{webhook}', {
          params: { path: { org, webhook: v.id } },
          body: v.patch,
        }),
      ),
    onSuccess: () => qc.invalidateQueries({ queryKey: keys.webhooks(org) }),
  });
}

export function useRemoveWebhook() {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    mutationFn: (id: string) =>
      unwrap(
        client.DELETE('/api/v1/orgs/{org}/webhooks/{webhook}', {
          params: { path: { org, webhook: id } },
        }),
      ),
    onSuccess: () => qc.invalidateQueries({ queryKey: keys.webhooks(org) }),
  });
}

/** A new signing secret, once. The old one stays valid for 24 hours. */
export function useRotateWebhookSecret() {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    gcTime: 0, // the answer holds the signing secret: do not keep it in the mutation cache
    mutationFn: (id: string) =>
      unwrap(
        client.POST('/api/v1/orgs/{org}/webhooks/{webhook}/rotate-secret', {
          params: { path: { org, webhook: id } },
        }),
      ),
    onSuccess: () => qc.invalidateQueries({ queryKey: keys.webhooks(org) }),
  });
}

/** One signed ping. The outcome (lastOkAt, lastStatus, lastError) is on the webhook, so the list is read again. */
export function useTestWebhook() {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    mutationFn: (id: string) =>
      unwrap(
        client.POST('/api/v1/orgs/{org}/webhooks/{webhook}/test', {
          params: { path: { org, webhook: id } },
        }),
      ),
    onSettled: () => qc.invalidateQueries({ queryKey: keys.webhooks(org) }),
  });
}

/**
 * The delivery log of one webhook: states, counts and status codes, never a body. Pages of 50, newest
 * first, optionally one state (LAUN-374, decisions-T124 #4).
 */
export function useWebhookDeliveries(id: string | null, state: string = '') {
  const org = useOrgSlug();
  return useInfiniteQuery({
    queryKey: [...keys.webhookDeliveries(org, id ?? ''), state] as const,
    enabled: id !== null,
    initialPageParam: undefined as string | undefined,
    queryFn: ({ pageParam }) =>
      unwrap(
        client.GET('/api/v1/orgs/{org}/webhooks/{webhook}/deliveries', {
          params: {
            path: { org, webhook: id ?? '' },
            query: {
              ...(state !== ''
                ? { state: state as 'pending' | 'sending' | 'sent' | 'skipped' | 'dead' }
                : {}),
              ...(pageParam ? { cursor: pageParam } : {}),
            },
          },
        }),
      ),
    getNextPageParam: (last) => last.nextCursor ?? undefined,
  });
}

/** Send a dead or skipped delivery again (same id). The log and the webhook list are read again. */
export function useRedeliverWebhook() {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    mutationFn: (v: { webhook: string; delivery: string }) =>
      unwrap(
        client.POST('/api/v1/orgs/{org}/webhooks/{webhook}/deliveries/{delivery}/redeliver', {
          params: { path: { org, webhook: v.webhook, delivery: v.delivery } },
        }),
      ),
    onSettled: (_d, _e, v) => {
      void qc.invalidateQueries({ queryKey: keys.webhookDeliveries(org, v.webhook) });
      void qc.invalidateQueries({ queryKey: keys.webhooks(org) });
    },
  });
}

// ---------- mobile push (LAUN-197, decisions-T35) ----------

/** The org's relay as the server says it: `configured` and the host, never the URL or the secret (admin only). */
export function usePushRelay() {
  const org = useOrgSlug();
  return useQuery({
    queryKey: keys.push(org),
    queryFn: () => unwrap(client.GET('/api/v1/orgs/{org}/push', { params: { path: { org } } })),
    staleTime: 30_000,
    refetchOnWindowFocus: false,
  });
}

/** Set the relay URL and/or its secret. An absent field keeps the stored value. */
export function useSavePushRelay() {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    mutationFn: (input: PushRelayInput) =>
      unwrap(client.PUT('/api/v1/orgs/{org}/push', { params: { path: { org } }, body: input })),
    onSuccess: (data) => {
      qc.setQueryData(keys.push(org), data);
      void qc.invalidateQueries({ queryKey: keys.notificationSettings(org) });
    },
  });
}

/** Remove the relay and the pushes that wait. Registered devices stay. */
export function useRemovePushRelay() {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    mutationFn: () => unwrap(client.DELETE('/api/v1/orgs/{org}/push', { params: { path: { org } } })),
    onSuccess: () =>
      Promise.all([
        qc.invalidateQueries({ queryKey: keys.push(org) }),
        qc.invalidateQueries({ queryKey: keys.notificationSettings(org) }),
      ]),
  });
}

/** Send a test push to the caller's own devices. The outcome is on the relay, and a dead device is gone. */
export function useTestPush() {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    mutationFn: () => unwrap(client.POST('/api/v1/orgs/{org}/push/test', { params: { path: { org } } })),
    onSettled: () =>
      Promise.all([
        qc.invalidateQueries({ queryKey: keys.push(org) }),
        qc.invalidateQueries({ queryKey: keys.pushDevices(org) }),
      ]),
  });
}

/** The caller's own devices. An agent token gets 403. */
export function usePushDevices() {
  const org = useOrgSlug();
  return useQuery({
    queryKey: keys.pushDevices(org),
    queryFn: () => unwrap(client.GET('/api/v1/orgs/{org}/me/push-devices', { params: { path: { org } } })),
    staleTime: 0,
    retry: false,
  });
}

/** Remove one of the caller's devices. */
export function useRemovePushDevice() {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    mutationFn: (id: string) =>
      unwrap(
        client.DELETE('/api/v1/orgs/{org}/me/push-devices/{device}', {
          params: { path: { org, device: id } },
        }),
      ),
    onSuccess: () =>
      Promise.all([
        qc.invalidateQueries({ queryKey: keys.pushDevices(org) }),
        // The Push choices show only while the member has a device.
        qc.invalidateQueries({ queryKey: keys.notificationSettings(org) }),
      ]),
  });
}

// ---------- onboarding state and the org's own settings (LAUN-98, server LAUN-56) ----------

/** The first-run checklist as the server works it out (org admin). Booleans and ids only, no platform setting. */
export function useOnboardingState() {
  const org = useOrgSlug();
  return useQuery({
    queryKey: keys.onboarding(org),
    queryFn: () => unwrap(client.GET('/api/v1/orgs/{org}/onboarding', { params: { path: { org } } })),
    staleTime: 30_000,
  });
}

/** Skip a step or undo the skip, for the whole org. The reply is the new state of the checklist. */
export function useSetOnboardingSkip() {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    mutationFn: (input: { step: OnboardingStepId; skipped: boolean }) =>
      unwrap(client.PUT('/api/v1/orgs/{org}/onboarding/skip', { params: { path: { org } }, body: input })),
    onSuccess: (data: Onboarding) => qc.setQueryData(keys.onboarding(org), data),
  });
}

/**
 * Record the sign-up mode as chosen (a platform admin). The PUT takes the whole settings, so this reads them
 * first and sends them back unchanged with `signupModeConfirmed: true`; no secret field is sent, so a stored
 * secret stays. A plain function, like `useSavePlatformSettings`.
 */
export function useConfirmSignupMode() {
  const qc = useQueryClient();
  const org = useOrgSlug();
  const save = useSavePlatformSettings();
  return async (): Promise<void> => {
    const s = await unwrap(client.GET('/api/v1/platform/settings'));
    await save({
      mailProvider: s.mailProvider,
      postmarkFrom: s.postmarkFrom,
      postmarkMessageStream: s.postmarkMessageStream,
      smtpHost: s.smtpHost,
      smtpPort: s.smtpPort,
      smtpSecurity: s.smtpSecurity,
      smtpUsername: s.smtpUsername,
      smtpFromAddress: s.smtpFromAddress,
      smtpFromName: s.smtpFromName,
      signupMode: s.signupMode,
      signupModeConfirmed: true,
    });
    await qc.invalidateQueries({ queryKey: keys.onboarding(org) });
  };
}

/** The org with its time zone and default team (the session holds only the name). */
export function useOrgDetail() {
  const org = useOrgSlug();
  return useQuery({
    queryKey: keys.orgDetail(org),
    queryFn: () => unwrap(client.GET('/api/v1/orgs/{org}', { params: { path: { org } } })),
    staleTime: 60_000,
    // A refetch on focus would reset the form.
    refetchOnWindowFocus: false,
  });
}

/** Change the name, time zone or default team. The sidebar reads the name from the session, so that follows. */
export function useUpdateOrg() {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    mutationFn: (input: UpdateOrgInput) =>
      unwrap(client.PATCH('/api/v1/orgs/{org}', { params: { path: { org } }, body: input })),
    onSuccess: (saved: Org) => {
      qc.setQueryData(keys.orgDetail(org), saved);
      qc.setQueryData<Session | null>(keys.session, (s) =>
        s ? { ...s, orgs: s.orgs.map((o) => (o.slug === org ? { ...o, name: saved.name } : o)) } : s,
      );
      void qc.invalidateQueries({ queryKey: keys.onboarding(org) });
    },
  });
}

/** Every org the caller belongs to, with its `avatarUrl` (LAUN-22). Off unless `enabled`. */
export function useOrgList(enabled: boolean) {
  return useQuery({
    queryKey: keys.orgList,
    queryFn: () => unwrap(client.GET('/api/v1/orgs')).then((r) => r.items),
    enabled,
    staleTime: 60_000,
    refetchOnWindowFocus: false,
  });
}

export type AvatarType = 'image/png' | 'image/jpeg' | 'image/gif' | 'image/webp';

/** Set or replace the org's logo (LAUN-22): prepare, PUT the bytes to the store, confirm. */
export function useSetOrgAvatar() {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    mutationFn: async (file: File) => {
      const prep = await unwrap(
        client.POST('/api/v1/orgs/{org}/avatar/prepare', {
          params: { path: { org } },
          body: { contentType: file.type as AvatarType, sizeBytes: file.size },
        }),
      );
      const put = await fetch(prep.uploadUrl, { method: 'PUT', headers: prep.headers, body: file });
      if (!put.ok) throw new Error('upload failed');
      return unwrap(
        client.PUT('/api/v1/orgs/{org}/avatar', {
          params: { path: { org } },
          body: { uploadKey: prep.uploadKey },
        }),
      );
    },
    onSuccess: (saved: Org) => afterOrgAvatar(qc, org, saved),
  });
}

/** Remove the org's logo. */
export function useClearOrgAvatar() {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    mutationFn: () => unwrap(client.DELETE('/api/v1/orgs/{org}/avatar', { params: { path: { org } } })),
    onSuccess: (saved: Org) => afterOrgAvatar(qc, org, saved),
  });
}

function afterOrgAvatar(qc: QueryClient, org: string, saved: Org) {
  qc.setQueryData(keys.orgDetail(org), saved);
  void qc.invalidateQueries({ queryKey: keys.orgList });
}

// ---------- invites, sign-up requests, platform admins ----------

/** Invites of the org. The list never holds a token. */
export function useInvites() {
  const org = useOrgSlug();
  return useQuery({
    queryKey: keys.invites(org),
    queryFn: () =>
      unwrap(
        client.GET('/api/v1/orgs/{org}/invites', { params: { path: { org }, query: { limit: 200 } } }),
      ).then((r) => r.items),
    staleTime: 15_000,
  });
}

/**
 * Create an invite. A plain function, NOT useMutation: without working mail the reply holds the invite link
 * (`secret`, `url`), and the mutation cache would keep it for minutes. The caller keeps it in state only.
 */
export function useCreateInvite() {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return async (input: InviteInput): Promise<CreatedInvite> => {
    const created = await unwrap(
      client.POST('/api/v1/orgs/{org}/invites', { params: { path: { org } }, body: input }),
    );
    void qc.invalidateQueries({ queryKey: keys.invites(org) });
    return created;
  };
}

export function useRevokeInvite() {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    mutationFn: (id: string) =>
      unwrap(client.DELETE('/api/v1/orgs/{org}/invites/{invite}', { params: { path: { org, invite: id } } })),
    onSuccess: () => void qc.invalidateQueries({ queryKey: keys.invites(org) }),
  });
}

/** Pending sign-up requests. Admins only; the server hides requests that wait for their confirm code. */
export function useSignups() {
  const org = useOrgSlug();
  return useQuery({
    queryKey: keys.signups(org),
    queryFn: () =>
      unwrap(
        client.GET('/api/v1/orgs/{org}/signups', {
          params: { path: { org }, query: { status: 'pending', limit: 200 } },
        }),
      ).then((r) => r.items),
    staleTime: 15_000,
  });
}

export function useApproveSignup() {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    // The body is the team access (decisions-T20 #29); none is `all`.
    mutationFn: ({ id, body }: { id: string; body?: SignupApproveInput }) =>
      unwrap(
        client.POST('/api/v1/orgs/{org}/signups/{signup}/approve', {
          params: { path: { org, signup: id } },
          body,
        }),
      ),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: keys.signups(org) });
      void qc.invalidateQueries({ queryKey: keys.members(org) });
    },
  });
}

export function useRejectSignup() {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    mutationFn: (v: { id: string; reason?: string; block: boolean }) =>
      unwrap(
        client.POST('/api/v1/orgs/{org}/signups/{signup}/reject', {
          params: { path: { org, signup: v.id } },
          body: { ...(v.reason ? { reason: v.reason } : {}), block: v.block },
        }),
      ),
    onSuccess: () => void qc.invalidateQueries({ queryKey: keys.signups(org) }),
  });
}

/** Delete every request that waits for its confirm code. The reply is a count. */
export function usePurgeUnconfirmed() {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    mutationFn: () =>
      unwrap(client.DELETE('/api/v1/orgs/{org}/signups/unconfirmed', { params: { path: { org } } })),
    onSuccess: () => void qc.invalidateQueries({ queryKey: keys.signups(org) }),
  });
}

export function usePlatformAdmins(enabled = true) {
  return useQuery({
    queryKey: keys.platformAdmins,
    enabled,
    queryFn: () => unwrap(client.GET('/api/v1/platform/admins')).then((r) => r.items),
    staleTime: 15_000,
    refetchOnWindowFocus: false,
  });
}

export function useAddPlatformAdmin() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (user: string) => unwrap(client.POST('/api/v1/platform/admins', { body: { user } })),
    onSuccess: () => void qc.invalidateQueries({ queryKey: keys.platformAdmins }),
  });
}

export function useRemovePlatformAdmin() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (id: string) =>
      unwrap(client.DELETE('/api/v1/platform/admins/{user}', { params: { path: { user: id } } })),
    onSuccess: () => void qc.invalidateQueries({ queryKey: keys.platformAdmins }),
  });
}

// ---------- issues ----------

export function useIssuesInfinite(filters: IssueFilters, extra: Partial<IssueApiQuery> = {}) {
  const org = useOrgSlug();
  const q = toApiQuery(filters, extra);
  return useInfiniteQuery({
    queryKey: keys.issueList(org, q as Record<string, unknown>),
    initialPageParam: undefined as string | undefined,
    queryFn: ({ pageParam }) =>
      // LAUN-288: a long filter goes in a POST body, so no request line is too long for the proxy.
      q.filter && !q.involved && encodeURIComponent(q.filter).length > MAX_URL_BYTES
        ? unwrap(
            client.POST('/api/v1/orgs/{org}/issues/search', {
              params: { path: { org } },
              body: searchBody(q, pageParam) as SearchBody,
            }),
          )
        : unwrap(
            client.GET('/api/v1/orgs/{org}/issues', {
              params: { path: { org }, query: { ...q, limit: PAGE, cursor: pageParam } },
            }),
          ),
    getNextPageParam: (last) => last.nextCursor ?? undefined,
  });
}

type SearchBody = NonNullable<
  paths['/api/v1/orgs/{org}/issues/search']['post']['requestBody']
>['content']['application/json'];

/** The POST /issues/search body of a list query: only what the search route takes. */
function searchBody(q: IssueApiQuery, cursor: string | undefined) {
  const adv = JSON.parse(q.filter ?? '{}') as FilterNode;
  const rules = flatRules(q);
  const filter: FilterNode = rules.length ? { and: [adv, ...rules] } : adv;
  return { filter, orderBy: q.orderBy, limit: PAGE, cursor };
}

export function useSubIssues(identifier: string) {
  const org = useOrgSlug();
  return useQuery({
    queryKey: keys.issueList(org, { parent: identifier }),
    queryFn: () =>
      unwrap(
        client.GET('/api/v1/orgs/{org}/issues', {
          params: { path: { org }, query: { parent: identifier, limit: 100 } },
        }),
      ).then((r) => r.items),
  });
}

/** `team` (a team key) limits the search to that team (LAUN-114); empty searches every team. */
export function useIssueSearch(text: string, enabled = true, team = '') {
  const org = useOrgSlug();
  const t = text.trim();
  return useQuery({
    queryKey: keys.issueSearch(org, t, team),
    enabled: enabled && t.length > 0,
    queryFn: () =>
      unwrap(
        client.GET('/api/v1/orgs/{org}/issues', {
          params: { path: { org }, query: { query: t, limit: 8, ...(team ? { team } : {}) } },
        }),
      ).then((r) => r.items),
    staleTime: 10_000,
  });
}

export function useIssue(identifier: string, placeholder?: Issue) {
  const org = useOrgSlug();
  return useQuery({
    queryKey: keys.issue(org, identifier),
    queryFn: () =>
      unwrap(
        client.GET('/api/v1/orgs/{org}/issues/{issue}', {
          params: {
            path: { org, issue: identifier },
            query: { include: 'relations,stateHistory,attachments,changeRequests' },
          },
        }),
      ),
    placeholderData: placeholder,
  });
}

/** The activity read stops here (20 pages of 250). The rows come oldest first, so a longer history loses the NEWEST. */
export const ACTIVITY_MAX_PAGES = 20;
export const ACTIVITY_PAGE = 250;

/**
 * The recorded changes of an issue (LAUN-49), oldest first, read to the end up to ACTIVITY_MAX_PAGES pages;
 * `truncated` says the end was not reached (the page then shows a note). The key sits under `issueDetails`, so
 * an `issue.updated` event refreshes it.
 */
export function useIssueActivity(identifier: string) {
  const org = useOrgSlug();
  return useQuery({
    queryKey: keys.issueActivity(org, identifier),
    queryFn: async () => {
      const items: ActivityEntry[] = [];
      let cursor: string | undefined;
      let truncated = false;
      for (let page = 0; page < ACTIVITY_MAX_PAGES; page++) {
        const r = await unwrap(
          client.GET('/api/v1/orgs/{org}/issues/{issue}/activity', {
            params: {
              path: { org, issue: identifier },
              query: { limit: ACTIVITY_PAGE, ...(cursor ? { cursor } : {}) },
            },
          }),
        );
        items.push(...r.items);
        if (!r.nextCursor) break;
        cursor = r.nextCursor;
        if (page === ACTIVITY_MAX_PAGES - 1) truncated = true;
      }
      return { items, truncated };
    },
  });
}

export function useComments(identifier: string) {
  const org = useOrgSlug();
  return useQuery({
    queryKey: keys.comments(org, identifier),
    queryFn: () =>
      unwrap(
        client.GET('/api/v1/orgs/{org}/issues/{issue}/comments', {
          params: { path: { org, issue: identifier } },
        }),
      ).then((r) => r.items),
  });
}

// ---------- cache helpers ----------

type AnyData = InfiniteData<IssueList> | IssueList | Issue | Issue[] | undefined;

/** The activity of an issue sits under `issueDetails` too, but it is a list of ActivityEntry, not issues. */
const notActivity = (q: { queryKey: readonly unknown[] }) => q.queryKey[4] !== 'activity';

function mapIssuesIn(data: AnyData, fn: (i: Issue) => Issue): AnyData {
  if (!data) return data;
  if (Array.isArray(data)) return data.map(fn);
  if ('pages' in data) return { ...data, pages: data.pages.map((p) => ({ ...p, items: p.items.map(fn) })) };
  if ('items' in data) return { ...data, items: data.items.map(fn) };
  return fn(data);
}

export function patchIssueInCaches(qc: QueryClient, org: string, id: string, patch: Partial<Issue>): void {
  const apply = (i: Issue): Issue => (i.id === id ? { ...i, ...patch } : i);
  qc.setQueriesData<AnyData>({ queryKey: keys.issues(org) }, (d) => mapIssuesIn(d, apply));
  qc.setQueriesData<AnyData>({ queryKey: keys.issueDetails(org), predicate: notActivity }, (d) =>
    mapIssuesIn(d, apply),
  );
}

/**
 * LAUN-29: show a board drop at once. Moves the issue next to its neighbour in every cached manual-order
 * list that holds both. A list in another order, or without the neighbour, is left alone (the state
 * patch still applies). The server's answer replaces all of this on the refetch.
 */
export function moveIssueInCaches(
  qc: QueryClient,
  org: string,
  id: string,
  placement: { placeAfter?: string; placeBefore?: string },
): void {
  const neighbour = placement.placeAfter ?? placement.placeBefore;
  qc.setQueriesData<AnyData>(
    {
      queryKey: keys.issues(org),
      predicate: (q) => (q.queryKey[4] as { orderBy?: string } | undefined)?.orderBy === 'manual',
    },
    (d) => {
      if (!d || Array.isArray(d) || !('pages' in d)) return d;
      let moved: Issue | undefined;
      const pages = d.pages.map((p) => {
        const at = p.items.findIndex((i) => i.id === id);
        if (at < 0) return p;
        moved = p.items[at];
        return { ...p, items: p.items.filter((_, k) => k !== at) };
      });
      if (!moved) return d;
      // No neighbour (an empty column, or no card of this team): the server puts a moved card on TOP
      // of its new column, so show it there: before the first other card of the same team and state.
      const top = !neighbour;
      const m = moved as Issue;
      for (let pi = 0; pi < pages.length; pi++) {
        const j = pages[pi]!.items.findIndex((i) =>
          top
            ? i.team.id === m.team.id && i.state.id === m.state.id
            : i.id === neighbour || i.identifier === neighbour,
        );
        if (j < 0) continue;
        const items = [...pages[pi]!.items];
        items.splice(placement.placeAfter ? j + 1 : j, 0, m);
        pages[pi] = { ...pages[pi]!, items };
        return { ...d, pages };
      }
      return d; // the neighbour is not loaded in this list
    },
  );
}

/**
 * LAUN-167: a state change sets the issue's `updatedAt` on the server, so in a list sorted by Updated (newest first)
 * it belongs at the top. Show it there at once; other sorts (Created, Priority, Manual) are not changed here.
 */
export function touchIssueInCaches(qc: QueryClient, org: string, id: string): void {
  qc.setQueriesData<AnyData>(
    {
      queryKey: keys.issues(org),
      predicate: (q) => (q.queryKey[4] as { orderBy?: string } | undefined)?.orderBy === 'updatedAt',
    },
    (d) => {
      if (!d || Array.isArray(d) || !('pages' in d) || d.pages.length === 0) return d;
      let moved: Issue | undefined;
      const pages = d.pages.map((p) => {
        const at = p.items.findIndex((i) => i.id === id);
        if (at < 0) return p;
        moved = p.items[at];
        return { ...p, items: p.items.filter((_, k) => k !== at) };
      });
      if (!moved) return d;
      pages[0] = { ...pages[0]!, items: [moved, ...pages[0]!.items] };
      return { ...d, pages };
    },
  );
}

export function findIssueInCaches(qc: QueryClient, org: string, id: string): Issue | undefined {
  let found: Issue | undefined;
  const visit = (d: AnyData) => {
    mapIssuesIn(d, (i) => {
      if (i.id === id && (!found || i.version > found.version)) found = i;
      return i;
    });
  };
  for (const [, d] of qc.getQueriesData<AnyData>({
    queryKey: keys.issueDetails(org),
    predicate: notActivity,
  }))
    visit(d);
  for (const [, d] of qc.getQueriesData<AnyData>({ queryKey: keys.issues(org) })) visit(d);
  return found;
}

// ---------- mutations ----------

export interface UpdateVars {
  issue: Issue;
  patch: Omit<UpdateIssueInput, 'version'>;
  /** What the cached issue should look like while the request is in flight. */
  optimistic?: Partial<Issue>;
  /**
   * The version the person's draft started from. A draft save (title, description) sends exactly this,
   * so an edit made elsewhere while the draft was open gives 409 instead of being overwritten.
   * Quick one-click edits leave it out; they use the newest cached version, then follow this tab's own writes.
   */
  baseVersion?: number;
  /** A board drop: the neighbour it lands next to, to move the card in the cached lists at once. */
  placement?: { placeAfter?: string; placeBefore?: string };
  /** LAUN-167: the update changes the state: in a list sorted by Updated the issue goes to the top at once. */
  touch?: boolean;
  /** Skip the compare-and-swap (never used by the UI; kept for tests). */
  noVersion?: boolean;
  /** LAUN-61: a group drop sends several updates in a row and refetches once at the end itself. */
  deferSettle?: boolean;
}

// This tab sends its writes to one issue ONE AT A TIME, in the order they were made (a FIFO per issue).
// Each write follows this tab's own earlier writes: `chain` maps the version a write sent to the version
// the server returned. A draft that started at version 3 stays valid after this tab's own write moved the
// issue 3 -> 4, because nobody else touched it. A step is recorded only when the reply is exactly one
// version above what was sent. A bigger jump means a write by another tab got in between, so nothing is
// recorded and a draft started before it gets a 409. (Known narrow residual: a no-op PATCH that the
// server re-reads after a foreign write also looks like +1. The client never sends known no-ops.)
interface OwnWrites {
  chain: Map<string, Map<number, number>>;
  tails: Map<string, Promise<void>>;
}
const ownWritesByClient = new WeakMap<QueryClient, OwnWrites>();
function ownWritesOf(qc: QueryClient): OwnWrites {
  let w = ownWritesByClient.get(qc);
  if (!w) {
    w = { chain: new Map(), tails: new Map() };
    ownWritesByClient.set(qc, w);
  }
  return w;
}
/** Forget this tab's own writes (on logout, or when another user signed in). */
export function resetOwnWrites(qc: QueryClient): void {
  ownWritesByClient.get(qc)?.chain.clear();
}
/** Follows this tab's own writes from `base`. Stops at the first step this tab did not make. */
export function followOwnWrites(chain: Map<number, number> | undefined, base: number): number {
  let v = base;
  const seen = new Set<number>();
  while (chain?.has(v) && !seen.has(v)) {
    seen.add(v);
    v = chain.get(v)!;
  }
  return v;
}

/** How long a write waits for the one before it. After that it goes on (and may 409). */
export const OWN_WRITE_WAIT_MS = 10_000;
/** Resolves when `p` settles or after `ms`. Returns false on timeout. */
export async function waitBounded(p: Promise<unknown>, ms: number = OWN_WRITE_WAIT_MS): Promise<boolean> {
  let timer: ReturnType<typeof setTimeout> | undefined;
  const timeout = new Promise<false>((r) => {
    timer = setTimeout(() => r(false), ms);
  });
  try {
    return await Promise.race([
      p.then(
        () => true,
        () => true,
      ),
      timeout,
    ]);
  } finally {
    clearTimeout(timer);
  }
}

/** True when the patch would change nothing for `cur`. Unknown fields: not a no-op. */
export function isNoopPatch(patch: Omit<UpdateIssueInput, 'version'>, cur: Issue): boolean {
  const keys = Object.keys(patch) as (keyof typeof patch)[];
  if (keys.length === 0) return false;
  const names = new Set(cur.labels.map((l) => l.name));
  return keys.every((k) => {
    const v = patch[k];
    switch (k) {
      case 'state':
        return v === cur.state.name || v === cur.state.id;
      case 'priority':
        return v === cur.priority;
      case 'assignee':
        return v === null ? cur.assignee === null : v === cur.assignee?.username;
      case 'delegate':
        return v === null ? cur.delegate === null : v === cur.delegate?.username;
      case 'addLabels':
        return (v as string[]).every((n) => names.has(n));
      case 'removeLabels':
        return (v as string[]).every((n) => !names.has(n));
      default:
        return false;
    }
  });
}

/**
 * Delete an issue (LAUN-201). Only a success drops the cached issue: a 403 or 404 must keep what is on screen.
 * The lists, the project counts and the cycle progress are refreshed either way.
 */
export function useDeleteIssue() {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    mutationFn: (identifier: string) =>
      unwrap(
        client.DELETE('/api/v1/orgs/{org}/issues/{issue}', {
          params: { path: { org, issue: identifier } },
        }),
      ),
    onSuccess: (_d, identifier) => qc.removeQueries({ queryKey: keys.issue(org, identifier) }),
    onSettled: () => {
      void qc.invalidateQueries({ queryKey: keys.issues(org) });
      void qc.invalidateQueries({ queryKey: ['org', org, 'cycle-progress'] });
      void qc.invalidateQueries({ queryKey: keys.projectsAll(org) });
      void qc.invalidateQueries({ queryKey: keys.projectDetails(org) });
    },
  });
}

export function useUpdateIssue() {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    mutationFn: async ({ issue, patch, noVersion, baseVersion }: UpdateVars) => {
      // Everything up to the next await runs when the write is made: take our place in the line
      // and remember which session we belong to.
      const own = ownWritesOf(qc);
      const epoch = getSessionEpoch();
      let finish!: () => void;
      const mine = new Promise<void>((r) => (finish = r));
      const prev = own.tails.get(issue.id);
      own.tails.set(issue.id, mine);
      try {
        if (prev) await waitBounded(prev);
        if (getSessionEpoch() !== epoch) throw new SessionChangedError(); // made as another user
        const chain = own.chain.get(issue.id);
        const latest = findIssueInCaches(qc, org, issue.id);
        let version: number;
        if (baseVersion !== undefined) {
          // A draft save: start from the version the draft began at, never from the cache.
          version = followOwnWrites(chain, baseVersion);
        } else {
          const cached = Math.max(issue.version, latest?.version ?? 0);
          version = followOwnWrites(chain, cached);
          // Judge against the issue as the page showed it: the cache already holds the optimistic edit.
          if (!noVersion && isNoopPatch(patch, issue)) return latest ?? issue; // nothing to send
        }
        const data = await unwrap(
          client.PATCH('/api/v1/orgs/{org}/issues/{issue}', {
            params: { path: { org, issue: issue.identifier } },
            body: noVersion ? patch : { ...patch, version },
          }),
        );
        if (data.version === version + 1) {
          let m = own.chain.get(issue.id);
          if (!m) own.chain.set(issue.id, (m = new Map()));
          m.set(version, data.version);
        }
        return data;
      } finally {
        finish();
        if (own.tails.get(issue.id) === mine) own.tails.delete(issue.id);
      }
    },
    onMutate: async ({ issue, optimistic, placement, touch }) => {
      await qc.cancelQueries({ queryKey: keys.issues(org) });
      await qc.cancelQueries({ queryKey: keys.issueDetails(org) });
      const snapshot = {
        gen: accessGeneration(qc, org), // a team-loss drop after this: the snapshot is not put back (T20 #76)
        lists: qc.getQueriesData<AnyData>({ queryKey: keys.issues(org) }),
        details: qc.getQueriesData<AnyData>({ queryKey: keys.issueDetails(org), predicate: notActivity }),
      };
      if (optimistic) patchIssueInCaches(qc, org, issue.id, optimistic);
      if (placement) moveIssueInCaches(qc, org, issue.id, placement);
      if (touch) touchIssueInCaches(qc, org, issue.id);
      return snapshot;
    },
    onError: (_e, _v, snapshot) => {
      if (!snapshot) return;
      restoreSnapshot(qc, org, snapshot.gen, [...snapshot.lists, ...snapshot.details]);
    },
    onSuccess: (data) => {
      // Keep version/updatedAt current so the next edit's compare-and-swap is right.
      patchIssueInCaches(qc, org, data.id, { version: data.version, updatedAt: data.updatedAt });
    },
    onSettled: (_d, _e, vars) => {
      if (vars.deferSettle) return;
      void qc.invalidateQueries({ queryKey: keys.issues(org) });
      void qc.invalidateQueries({ queryKey: keys.issueDetails(org) });
      // The assignee is a reason (LAUN-38): the subscription view is computed live by the server.
      void qc.invalidateQueries({ queryKey: keys.issueSubscriptions(org) });
      refreshProjectCounts(qc, org); // the project's issue counts (LAUN-170)
    },
  });
}

export function useCreateIssue() {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    mutationFn: ({ input, idempotencyKey }: { input: CreateIssueInput; idempotencyKey: string }) =>
      unwrap(
        client.POST('/api/v1/orgs/{org}/issues', {
          params: { path: { org }, header: { 'Idempotency-Key': idempotencyKey } },
          body: input,
        }),
      ),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: keys.issues(org) });
      refreshProjectCounts(qc, org);
    },
  });
}

export function useCreateComment(identifier: string) {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    mutationFn: ({
      body,
      parentId,
      idempotencyKey,
    }: {
      body: string;
      parentId?: string;
      idempotencyKey: string;
    }) =>
      unwrap(
        client.POST('/api/v1/orgs/{org}/issues/{issue}/comments', {
          params: { path: { org, issue: identifier }, header: { 'Idempotency-Key': idempotencyKey } },
          body: { body, parentId },
        }),
      ),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: keys.comments(org, identifier) });
      // A commenter is a reason (LAUN-38).
      void qc.invalidateQueries({ queryKey: keys.issueSubscription(org, identifier) });
    },
  });
}

/** Make an issue, or a sub-issue of the comment's issue, from a comment (LAUN-261, decisions-T60). */
export function useIssueFromComment() {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    mutationFn: ({
      id,
      asSubIssue,
      idempotencyKey,
    }: {
      id: string;
      asSubIssue: boolean;
      idempotencyKey: string;
    }) =>
      unwrap(
        client.POST('/api/v1/orgs/{org}/comments/{comment}/issues', {
          params: { path: { org, comment: id }, header: { 'Idempotency-Key': idempotencyKey } },
          body: { asSubIssue },
        }),
      ),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: keys.issues(org) });
      refreshProjectCounts(qc, org);
    },
  });
}

export function useEditComment(identifier: string) {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    mutationFn: ({ id, body }: { id: string; body: string }) =>
      unwrap(
        client.PATCH('/api/v1/orgs/{org}/comments/{comment}', {
          params: { path: { org, comment: id } },
          body: { body },
        }),
      ),
    onSuccess: () => void qc.invalidateQueries({ queryKey: keys.comments(org, identifier) }),
  });
}

export function useDeleteComment(identifier: string) {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    mutationFn: (id: string) =>
      unwrap(
        client.DELETE('/api/v1/orgs/{org}/comments/{comment}', { params: { path: { org, comment: id } } }),
      ),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: keys.comments(org, identifier) });
      // A commenter is a reason (LAUN-38).
      void qc.invalidateQueries({ queryKey: keys.issueSubscription(org, identifier) });
    },
  });
}

/** Delete an attachment (LAUN-331, decisions-T49). The issue details carry the list, so they refetch. */
export function useDeleteAttachment() {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    mutationFn: (id: string) =>
      unwrap(
        client.DELETE('/api/v1/orgs/{org}/attachments/{attachment}', {
          params: { path: { org, attachment: id } },
        }),
      ),
    onSettled: () => void qc.invalidateQueries({ queryKey: keys.issueDetails(org) }),
  });
}

export function useCreateRelation(identifier: string) {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    mutationFn: ({
      type,
      issue,
      idempotencyKey,
    }: {
      type: RelationType;
      issue: string;
      idempotencyKey: string;
    }) =>
      unwrap(
        client.POST('/api/v1/orgs/{org}/issues/{issue}/relations', {
          params: { path: { org, issue: identifier }, header: { 'Idempotency-Key': idempotencyKey } },
          body: { type, issue },
        }),
      ),
    onSuccess: () => void qc.invalidateQueries({ queryKey: keys.issueDetails(org) }),
  });
}

/** LAUN-314: the rule-based hints of one issue. `enabled` false reads nothing. */
export function useIssueSuggestions(identifier: string, enabled = true) {
  const org = useOrgSlug();
  return useQuery({
    queryKey: keys.issueSuggestions(org, identifier),
    enabled,
    queryFn: () =>
      unwrap(
        client.GET('/api/v1/orgs/{org}/issues/{issue}/suggestions', {
          params: { path: { org, issue: identifier } },
        }),
      ),
  });
}

/** Accept (applies the hint through the normal write) or dismiss (hides it for the caller). */
export function useDecideSuggestion(identifier: string) {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    mutationFn: ({
      accept,
      kind,
      value,
      idempotencyKey,
    }: {
      accept: boolean;
      kind: SuggestionKind;
      value: string;
      idempotencyKey: string;
    }) =>
      accept
        ? unwrap(
            client.POST('/api/v1/orgs/{org}/issues/{issue}/suggestions/accept', {
              params: { path: { org, issue: identifier }, header: { 'Idempotency-Key': idempotencyKey } },
              body: { kind, value },
            }),
          )
        : unwrap(
            client.POST('/api/v1/orgs/{org}/issues/{issue}/suggestions/dismiss', {
              params: { path: { org, issue: identifier } },
              body: { kind, value },
            }),
          ),
    onSuccess: (data, v) => {
      qc.setQueryData(keys.issueSuggestions(org, identifier), data);
      // An accept changed the issue (label, assignee or relation); a dismissal did not.
      if (v.accept) void qc.invalidateQueries({ queryKey: keys.issueDetails(org) });
    },
  });
}

export function useDeleteRelation(identifier: string) {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    mutationFn: (relation: string) =>
      unwrap(
        client.DELETE('/api/v1/orgs/{org}/issues/{issue}/relations/{relation}', {
          params: { path: { org, issue: identifier, relation } },
        }),
      ),
    onSuccess: () => void qc.invalidateQueries({ queryKey: keys.issueDetails(org) }),
  });
}

export function useCreateLabel() {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    // `team` makes a team label (decisions-T21 #7); without it the label is org-wide.
    mutationFn: ({ name, team }: { name: string; team?: string }) =>
      unwrap(
        client.POST('/api/v1/orgs/{org}/labels', {
          params: { path: { org } },
          body: { name, color: '#95a2b3', ...(team ? { team } : {}) },
        }),
      ),
    onSuccess: () => void qc.invalidateQueries({ queryKey: keys.labels(org) }),
  });
}

// ---------- notification settings (LAUN-36) ----------

/** The caller's settings, resolved by the server (decisions-T13 #32). The web app never recomputes a value. */
export function useNotificationSettings() {
  const org = useOrgSlug();
  return useQuery({
    queryKey: keys.notificationSettings(org),
    queryFn: () =>
      unwrap(client.GET('/api/v1/orgs/{org}/me/notification-settings', { params: { path: { org } } })),
    staleTime: 60_000,
    // A refetch on focus could put an older view over a change that is being saved.
    refetchOnWindowFocus: false,
  });
}

/**
 * The writes of the page. Plain functions (no mutation cache): every write answers the whole resolved view,
 * which replaces the cached one. A follow answers 204, so the cached list of followed teams is edited.
 */
export function useNotificationWrites() {
  const org = useOrgSlug();
  const qc = useQueryClient();
  const key = keys.notificationSettings(org);
  return {
    saveGlobal: async (input: NotificationSettingsInput): Promise<void> => {
      const saved = await unwrap(
        client.PUT('/api/v1/orgs/{org}/me/notification-settings', { params: { path: { org } }, body: input }),
      );
      qc.setQueryData(key, saved);
    },
    saveTeam: async (team: string, input: NotificationTeamSettingsInput): Promise<void> => {
      const saved = await unwrap(
        client.PUT('/api/v1/orgs/{org}/me/notification-settings/teams/{team}', {
          params: { path: { org, team } },
          body: input,
        }),
      );
      qc.setQueryData(key, saved);
    },
    follow: async (team: { id: string; key: string }, on: boolean): Promise<void> => {
      const path = { params: { path: { org, team: team.key } } };
      await unwrap(
        on
          ? client.PUT('/api/v1/orgs/{org}/me/teams/{team}/follow', path)
          : client.DELETE('/api/v1/orgs/{org}/me/teams/{team}/follow', path),
      );
      qc.setQueryData<NotificationSettings>(key, (old) =>
        old
          ? {
              ...old,
              follows: on
                ? [...new Set([...old.follows, team.id])]
                : old.follows.filter((f) => f !== team.id),
            }
          : old,
      );
    },
  };
}

/** The one-click unsubscribe (LAUN-34). Public: the token in the path is the credential. */
export function unsubscribeEmail(token: string): Promise<void> {
  return unwrap(
    client.POST('/api/v1/notifications/unsubscribe/{token}', { params: { path: { token } } }),
  ).then(() => undefined);
}

// ---------- issue subscription (LAUN-38) ----------

/**
 * The caller's subscription state of one issue. No retry: a 403 (an agent token) or a 404 means "no control",
 * and the page must not wait on it. The server computes the reasons; the web app never does.
 */
export function useIssueSubscription(identifier: string) {
  const org = useOrgSlug();
  return useQuery({
    queryKey: keys.issueSubscription(org, identifier),
    queryFn: () =>
      unwrap(
        client.GET('/api/v1/orgs/{org}/issues/{issue}/subscription', {
          params: { path: { org, issue: identifier } },
        }),
      ),
    retry: false,
    refetchOnWindowFocus: false,
  });
}

/** `true` subscribes, `false` mutes, `null` removes the stored row (back to the implicit rules). */
export function useSetIssueSubscription(identifier: string) {
  const org = useOrgSlug();
  const qc = useQueryClient();
  const key = keys.issueSubscription(org, identifier);
  return useMutation({
    mutationFn: async (subscribed: boolean | null): Promise<void> => {
      const params = { params: { path: { org, issue: identifier } } };
      if (subscribed === null) {
        await unwrap(client.DELETE('/api/v1/orgs/{org}/issues/{issue}/subscription', params));
        // Not awaited: a failed re-read must not look like a failed save.
        void qc.invalidateQueries({ queryKey: key });
        return;
      }
      const saved = await unwrap(
        client.PUT('/api/v1/orgs/{org}/issues/{issue}/subscription', { ...params, body: { subscribed } }),
      );
      qc.setQueryData(key, saved);
    },
  });
}

/**
 * LAUN-292 (decisions-T61): which of my assigned issues are blocked, and which are in a current cycle. Two reads of open
 * issues, at most 4 pages of 250 ids each, filtered on the server (it knows the blockers and the cycles the caller may see).
 */
export function useFocusSets(enabled: boolean) {
  const org = useOrgSlug();
  // Open issues only (a done issue is never Blocked or Current cycle, so it must not eat the cap), and follow the
  // cursor for at most FOCUS_PAGES pages of 250.
  const read = async (extra: { blocked?: boolean; cycle?: string }) => {
    const ids: string[] = [];
    let cursor: string | undefined;
    for (let page = 0; page < FOCUS_PAGES; page++) {
      const r = await unwrap(
        client.GET('/api/v1/orgs/{org}/issues', {
          params: {
            path: { org },
            query: {
              assignee: 'me',
              stateType: 'triage,backlog,unstarted,started',
              limit: 250,
              cursor,
              ...extra,
            },
          },
        }),
      );
      ids.push(...r.items.map((i) => i.id));
      cursor = r.nextCursor ?? undefined;
      if (!cursor) break;
    }
    return ids;
  };
  return useQuery({
    queryKey: [...keys.issues(org), 'focus-sets'] as const,
    enabled,
    queryFn: async () => {
      const [blocked, cycle] = await Promise.all([read({ blocked: true }), read({ cycle: 'active' })]);
      return { blocked: new Set(blocked), cycle: new Set(cycle) };
    },
  });
}

const FOCUS_PAGES = 4;

/**
 * LAUN-292: subscribe, or unsubscribe, every issue of a selection. The same rule as the issue page: an unsubscribe
 * removes the stored row, or mutes the issue when an implicit reason (creator, assignee, commenter) still holds.
 * A subscription change emits no event (it is private), so the lists are refreshed here. Returns the number that failed.
 */
export function useBulkSubscription() {
  const org = useOrgSlug();
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async ({ identifiers, subscribe }: { identifiers: string[]; subscribe: boolean }) => {
      let failed = 0;
      for (const issue of identifiers) {
        const params = { params: { path: { org, issue } } };
        try {
          if (subscribe) {
            await unwrap(
              client.PUT('/api/v1/orgs/{org}/issues/{issue}/subscription', {
                ...params,
                body: { subscribed: true },
              }),
            );
          } else {
            const s = await unwrap(client.GET('/api/v1/orgs/{org}/issues/{issue}/subscription', params));
            const implicit = s.reasons.some((r) => r === 'creator' || r === 'assignee' || r === 'commenter');
            if (implicit) {
              if (s.state !== 'muted') {
                await unwrap(
                  client.PUT('/api/v1/orgs/{org}/issues/{issue}/subscription', {
                    ...params,
                    body: { subscribed: false },
                  }),
                );
              }
            } else {
              await unwrap(client.DELETE('/api/v1/orgs/{org}/issues/{issue}/subscription', params));
            }
          }
        } catch {
          failed += 1;
        }
      }
      return failed;
    },
    onSettled: () => {
      void qc.invalidateQueries({ queryKey: keys.issues(org) });
      void qc.invalidateQueries({ queryKey: keys.issueSubscriptions(org) });
    },
  });
}

// ---------- cycle calendar feed (LAUN-269, decisions-T77) ----------

/** The caller's feed state. It never holds the URL. An agent token gets 403. */
export function useCalendarFeed() {
  const org = useOrgSlug();
  return useQuery({
    queryKey: keys.calendarFeed(org),
    queryFn: () => unwrap(client.GET('/api/v1/orgs/{org}/me/calendar-feed', { params: { path: { org } } })),
    staleTime: 0,
    retry: false,
  });
}

/** Make the feed, or make a new URL (the old one stops). The answer holds the URL once: keep it out of the cache. */
export function useMakeCalendarFeed() {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    mutationFn: () =>
      unwrap(client.PUT('/api/v1/orgs/{org}/me/calendar-feed', { params: { path: { org } } })),
    onSuccess: () => qc.invalidateQueries({ queryKey: keys.calendarFeed(org) }),
  });
}

/** Turn the feed off: its URL stops at once. */
export function useRevokeCalendarFeed() {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    mutationFn: () =>
      unwrap(client.DELETE('/api/v1/orgs/{org}/me/calendar-feed', { params: { path: { org } } })),
    onSuccess: () => qc.invalidateQueries({ queryKey: keys.calendarFeed(org) }),
  });
}

// ---------- personal webhooks (LAUN-229, decisions-T40) ----------

/** The caller's own webhooks: the host, never the URL. An agent token gets 403. */
export function usePersonalWebhooks() {
  const org = useOrgSlug();
  return useQuery({
    queryKey: keys.personalWebhooks(org),
    queryFn: () => unwrap(client.GET('/api/v1/orgs/{org}/me/webhooks', { params: { path: { org } } })),
    staleTime: 0,
    retry: false,
  });
}

/** Add a webhook. The URL goes in the body once and is never read back. */
export function useCreatePersonalWebhook() {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    mutationFn: (input: PersonalWebhookCreate) =>
      unwrap(client.POST('/api/v1/orgs/{org}/me/webhooks', { params: { path: { org } }, body: input })),
    onSuccess: () => qc.invalidateQueries({ queryKey: keys.personalWebhooks(org) }),
  });
}

/** Change a webhook. An absent field keeps its value; `webhookUrl` replaces the stored URL. */
export function useUpdatePersonalWebhook() {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    mutationFn: (v: { id: string; patch: PersonalWebhookPatch }) =>
      unwrap(
        client.PATCH('/api/v1/orgs/{org}/me/webhooks/{webhook}', {
          params: { path: { org, webhook: v.id } },
          body: v.patch,
        }),
      ),
    onSuccess: () => qc.invalidateQueries({ queryKey: keys.personalWebhooks(org) }),
  });
}

/** Remove a webhook and its posts. */
export function useRemovePersonalWebhook() {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    mutationFn: (id: string) =>
      unwrap(
        client.DELETE('/api/v1/orgs/{org}/me/webhooks/{webhook}', {
          params: { path: { org, webhook: id } },
        }),
      ),
    onSuccess: () => qc.invalidateQueries({ queryKey: keys.personalWebhooks(org) }),
  });
}

/** Post the fixed test message. The outcome is on the webhook, so the list is read again. */
export function useTestPersonalWebhook() {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    mutationFn: (id: string) =>
      unwrap(
        client.POST('/api/v1/orgs/{org}/me/webhooks/{webhook}/test', {
          params: { path: { org, webhook: id } },
        }),
      ),
    onSettled: () => qc.invalidateQueries({ queryKey: keys.personalWebhooks(org) }),
  });
}

/**
 * Start a move export (LAUN-250). A plain function, NOT useMutation: the answer holds the passphrase and the
 * ticket, and the query cache must never keep them. The caller holds them in component state and drops them.
 */
export function startMoveExport(includeAttachments: boolean) {
  return unwrap(client.POST('/api/v1/platform/move/export', { body: { includeAttachments } }));
}

/** LAUN-267: POST /issues/bulk-create: several issues of one team in one transaction, all or none. */
export function useBulkCreateIssues() {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    mutationFn: ({ input, idempotencyKey }: { input: BulkCreateIssuesInput; idempotencyKey: string }) =>
      unwrap(
        client.POST('/api/v1/orgs/{org}/issues/bulk-create', {
          params: { path: { org }, header: { 'Idempotency-Key': idempotencyKey } },
          body: input,
        }),
      ),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: keys.issues(org) });
      refreshProjectCounts(qc, org);
    },
  });
}

/**
 * The diff of one linked change request (LAUN-333). Read on demand, once the Changes row is opened. It is source
 * code: the browser keeps it for a minute, like the server, and it is never persisted. No retry: a host failure is
 * shown with a button.
 */
export function useChangeRequestDiff(issue: string, link: string, enabled: boolean) {
  const org = useOrgSlug();
  return useQuery({
    queryKey: keys.crDiff(org, issue, link),
    enabled,
    retry: false,
    staleTime: 60_000,
    gcTime: 60_000,
    queryFn: () =>
      unwrap(
        client.GET('/api/v1/orgs/{org}/issues/{issue}/change-requests/{link}/diff', {
          params: { path: { org, issue, link } },
        }),
      ),
  });
}
// ---------- a team's inbound webhooks (LAUN-318, decisions-T109) ----------

/** The hooks of one team (admin only). A hook never shows its secret again. */
export function useInboundHooks(team: string) {
  const org = useOrgSlug();
  return useQuery({
    queryKey: keys.inboundHooks(org, team),
    queryFn: () =>
      unwrap(
        client.GET('/api/v1/orgs/{org}/teams/{team}/inbound-hooks', { params: { path: { org, team } } }),
      ).then((r) => r.items),
    staleTime: 30_000,
    refetchOnWindowFocus: false,
  });
}

/** Add a hook. The answer holds the secret, once. */
export function useCreateInboundHook(team: string) {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    mutationFn: (body: { name: string; kind: 'generic' | 'sentry' }) =>
      unwrap(
        client.POST('/api/v1/orgs/{org}/teams/{team}/inbound-hooks', {
          params: { path: { org, team } },
          body,
        }),
      ),
    onSuccess: () => void qc.invalidateQueries({ queryKey: keys.inboundHooks(org, team) }),
  });
}

/** Rename, switch the kind, enable or disable a hook, or rotate its secret (the answer then holds it). */
export function usePatchInboundHook(team: string) {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    mutationFn: (v: {
      hook: string;
      body: { name?: string; kind?: 'generic' | 'sentry'; enabled?: boolean; rotateSecret?: boolean };
    }) =>
      unwrap(
        client.PATCH('/api/v1/orgs/{org}/teams/{team}/inbound-hooks/{hook}', {
          params: { path: { org, team, hook: v.hook } },
          body: v.body,
        }),
      ),
    onSuccess: () => void qc.invalidateQueries({ queryKey: keys.inboundHooks(org, team) }),
  });
}

export function useDeleteInboundHook(team: string) {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    mutationFn: (hook: string) =>
      unwrap(
        client.DELETE('/api/v1/orgs/{org}/teams/{team}/inbound-hooks/{hook}', {
          params: { path: { org, team, hook } },
        }),
      ),
    onSuccess: () => void qc.invalidateQueries({ queryKey: keys.inboundHooks(org, team) }),
  });
}
