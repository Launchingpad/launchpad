import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useOrgSlug } from './org';
import { client, unwrap } from './client';
import { keys } from './keys';
import { uuid } from '../lib/uuid';

/** The versions of an issue description, newest first, without text (LAUN-262). */
export function useDescriptionVersions(identifier: string) {
  const org = useOrgSlug();
  return useQuery({
    queryKey: keys.issueDescVersions(org, identifier),
    queryFn: async () =>
      (
        await unwrap(
          client.GET('/api/v1/orgs/{org}/issues/{issue}/description-versions', {
            params: { path: { org, issue: identifier } },
          }),
        )
      ).items,
  });
}

/** One version with its text. */
export function useDescriptionVersion(identifier: string, versionId: string | null) {
  const org = useOrgSlug();
  return useQuery({
    queryKey: keys.issueDescVersion(org, identifier, versionId ?? ''),
    enabled: versionId !== null,
    queryFn: () =>
      unwrap(
        client.GET('/api/v1/orgs/{org}/issues/{issue}/description-versions/{version}', {
          params: { path: { org, issue: identifier, version: versionId! } },
        }),
      ),
  });
}

/** Restore is a normal issue update: the issue and its lists are refetched. */
export function useRestoreDescriptionVersion(identifier: string) {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    mutationFn: (versionId: string) =>
      unwrap(
        client.POST('/api/v1/orgs/{org}/issues/{issue}/description-versions/{version}/restore', {
          params: {
            path: { org, issue: identifier, version: versionId },
            header: { 'Idempotency-Key': uuid() },
          },
        }),
      ),
    onSettled: () => {
      void qc.invalidateQueries({ queryKey: keys.issue(org, identifier) });
      void qc.invalidateQueries({ queryKey: keys.issues(org) });
    },
  });
}

/**
 * Clear history (admin scope, LAUN-359): every version but the live one is deleted. The cached texts of the
 * deleted versions are dropped, not only marked stale, so no removed text stays in memory.
 */
export function useClearDescriptionHistory(identifier: string) {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    mutationFn: () =>
      unwrap(
        client.DELETE('/api/v1/orgs/{org}/issues/{issue}/description-versions', {
          params: { path: { org, issue: identifier } },
        }),
      ),
    onSettled: () => {
      // The list key has 5 parts; a version's key has 6.
      qc.removeQueries({
        queryKey: keys.issueDescVersions(org, identifier),
        predicate: (q) => q.queryKey.length > 5,
      });
      void qc.invalidateQueries({ queryKey: keys.issueDescVersions(org, identifier) });
    },
  });
}
