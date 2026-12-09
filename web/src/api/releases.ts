import { useInfiniteQuery, useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { client, unwrap } from './client';
import { keys } from './keys';
import { useOrgSlug } from './org';
import type { components } from './schema';

export type Release = components['schemas']['Release'];
export type ReleaseDetail = components['schemas']['ReleaseDetail'];
export type ReleasePipeline = components['schemas']['ReleasePipeline'];
export type ReleaseStage = components['schemas']['ReleaseStage'];

const PAGE = 100;

/** A team's release pipeline (LAUN-398, decisions-T119): its stages in order. */
export function useReleasePipeline(team: string | undefined) {
  const org = useOrgSlug();
  return useQuery({
    queryKey: [...keys.releases(org), team, 'pipeline'],
    enabled: !!team,
    queryFn: () =>
      unwrap(
        client.GET('/api/v1/orgs/{org}/teams/{team}/release-pipeline', {
          params: { path: { org, team: team! } },
        }),
      ),
  });
}

/** A team's releases, newest first, read with the cursor (decisions-T137 #1). */
export function useReleases(team: string | undefined) {
  const org = useOrgSlug();
  return useInfiniteQuery({
    queryKey: [...keys.releases(org), team, 'list'],
    enabled: !!team,
    initialPageParam: undefined as string | undefined,
    queryFn: ({ pageParam }) =>
      unwrap(
        client.GET('/api/v1/orgs/{org}/teams/{team}/releases', {
          params: { path: { org, team: team! }, query: { limit: PAGE, cursor: pageParam } },
        }),
      ),
    getNextPageParam: (last) => last.nextCursor ?? undefined,
  });
}

/** One release with its issues and its notes. */
export function useRelease(team: string | undefined, id: string | undefined) {
  const org = useOrgSlug();
  return useQuery({
    queryKey: [...keys.releases(org), team, 'one', id],
    enabled: !!team && !!id,
    queryFn: () =>
      unwrap(
        client.GET('/api/v1/orgs/{org}/teams/{team}/releases/{release}', {
          params: { path: { org, team: team!, release: id! } },
        }),
      ),
  });
}

/** Every release write refetches the lists and the open release; issue lists too (a stage can move issues). */
function useAfterWrite() {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return () => {
    void qc.invalidateQueries({ queryKey: keys.releases(org) });
    void qc.invalidateQueries({ queryKey: keys.issues(org) });
    void qc.invalidateQueries({ queryKey: keys.issueDetails(org) });
  };
}

export function useCreateRelease(team: string) {
  const org = useOrgSlug();
  const after = useAfterWrite();
  return useMutation({
    mutationFn: (body: components['schemas']['CreateReleaseInput']) =>
      unwrap(
        client.POST('/api/v1/orgs/{org}/teams/{team}/releases', { params: { path: { org, team } }, body }),
      ),
    onSettled: after,
  });
}

export function useUpdateRelease(team: string) {
  const org = useOrgSlug();
  const after = useAfterWrite();
  return useMutation({
    mutationFn: ({ id, ...body }: { id: string } & components['schemas']['UpdateReleaseInput']) =>
      unwrap(
        client.PATCH('/api/v1/orgs/{org}/teams/{team}/releases/{release}', {
          params: { path: { org, team, release: id } },
          body,
        }),
      ),
    onSettled: after,
  });
}

export function useLinkReleaseIssues(team: string) {
  const org = useOrgSlug();
  const after = useAfterWrite();
  return useMutation({
    mutationFn: ({ id, issues }: { id: string; issues: string[] }) =>
      unwrap(
        client.POST('/api/v1/orgs/{org}/teams/{team}/releases/{release}/issues', {
          params: { path: { org, team, release: id } },
          body: { issues },
        }),
      ),
    onSettled: after,
  });
}

export function useUnlinkReleaseIssue(team: string) {
  const org = useOrgSlug();
  const after = useAfterWrite();
  return useMutation({
    mutationFn: ({ id, issue }: { id: string; issue: string }) =>
      unwrap(
        client.DELETE('/api/v1/orgs/{org}/teams/{team}/releases/{release}/issues/{issue}', {
          params: { path: { org, team, release: id, issue } },
        }),
      ),
    onSettled: after,
  });
}
