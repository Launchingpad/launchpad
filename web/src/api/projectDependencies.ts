import { useCallback, useMemo } from 'react';
import { useMutation, useQueries, useQuery, useQueryClient } from '@tanstack/react-query';
import { client, unwrap } from './client';
import { keys } from './keys';
import { useOrgSlug } from './org';
import { refreshProjectCounts } from './events';
import { uuid } from '../lib/uuid';
import type { components } from './schema';

export type ProjectDependency = components['schemas']['ProjectDependency'];
export type ProjectDependencies = components['schemas']['ProjectDependencies'];

/** The dependency edges of one project (LAUN-274): an edge to a project the caller cannot see is not in the answer. */
export function useProjectDependencies(projectId: string) {
  const org = useOrgSlug();
  return useQuery({
    queryKey: keys.projectDependencies(org, projectId),
    queryFn: () =>
      unwrap(
        client.GET('/api/v1/orgs/{org}/projects/{project}/dependencies', {
          params: { path: { org, project: projectId } },
        }),
      ),
    // An edge change may emit no event this viewer reads (a viewer who sees both ends through different teams),
    // so the list is read again when the window gets focus, and is never kept fresh for long.
    staleTime: 5_000,
    refetchOnWindowFocus: 'always',
  });
}

/**
 * LAUN-369: the edges among a list of projects for the timeline. Only a project whose counts (the server sends the edges
 * the caller sees) are above zero is read, one call each, with the same key as the project page, so the cache is shared.
 */
export function useProjectDependencyReads(
  projects: { id: string; dependencies: { blocks: number; blockedBy: number } }[],
  enabled: boolean,
) {
  const org = useOrgSlug();
  const withEdges = useMemo(
    () => projects.filter((p) => p.dependencies.blocks + p.dependencies.blockedBy > 0),
    [projects],
  );
  // A stable combine, so the result is reused while the query results do not change.
  const combine = useCallback(
    (rs: { data: ProjectDependencies | undefined }[]) =>
      rs.flatMap((r, i) =>
        r.data ? [{ projectId: withEdges[i]!.id, blocks: r.data.blocks, blockedBy: r.data.blockedBy }] : [],
      ),
    [withEdges],
  );
  return useQueries({
    queries: withEdges.map((p) => ({
      queryKey: keys.projectDependencies(org, p.id),
      // Same data shape as useProjectDependencies: the two share one cache entry.
      queryFn: () =>
        unwrap(
          client.GET('/api/v1/orgs/{org}/projects/{project}/dependencies', {
            params: { path: { org, project: p.id } },
          }),
        ),
      enabled,
      staleTime: 5_000,
    })),
    combine,
  });
}

/** Add an edge: `blocks` (this project blocks the other) or `blockedBy`. */
export function useAddProjectDependency(projectId: string) {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    mutationFn: ({ type, otherId }: { type: 'blocks' | 'blockedBy'; otherId: string }) =>
      unwrap(
        client.POST('/api/v1/orgs/{org}/projects/{project}/dependencies', {
          params: { path: { org, project: projectId }, header: { 'Idempotency-Key': uuid() } },
          body: { type, projectId: otherId },
        }),
      ),
    onSettled: () => {
      void qc.invalidateQueries({ queryKey: ['org', org, 'project-dependencies'] });
      refreshProjectCounts(qc, org);
    },
  });
}

export function useRemoveProjectDependency(projectId: string) {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    mutationFn: (dependencyId: string) =>
      unwrap(
        client.DELETE('/api/v1/orgs/{org}/projects/{project}/dependencies/{dependency}', {
          params: { path: { org, project: projectId, dependency: dependencyId } },
        }),
      ),
    onSettled: () => {
      void qc.invalidateQueries({ queryKey: ['org', org, 'project-dependencies'] });
      refreshProjectCounts(qc, org);
    },
  });
}
