import { useQuery, useQueryClient } from '@tanstack/react-query';
import { client, unwrap } from './client';
import { keys } from './keys';
import { useOrgSlug } from './org';
import type { ProjectFollow, ProjectFollowInput } from './types';

// The caller's project follows (LAUN-277, decisions-T73). The server decides what the follow notifies; this
// only reads the list and writes the four choices.

/**
 * The follows of the projects the caller sees. No retry: a 403 (an agent token) means "no control", and the
 * page must not wait on it.
 */
export function useProjectFollows() {
  const org = useOrgSlug();
  return useQuery({
    queryKey: keys.projectFollows(org),
    queryFn: async () =>
      (await unwrap(client.GET('/api/v1/orgs/{org}/me/project-follows', { params: { path: { org } } })))
        .items,
    retry: false,
    refetchOnWindowFocus: false,
  });
}

/** The writes: plain functions, each edits the cached list. A choice left out of `input` keeps its value. */
export function useProjectFollowWrites() {
  const org = useOrgSlug();
  const qc = useQueryClient();
  const key = keys.projectFollows(org);
  return {
    save: async (project: string, input: ProjectFollowInput = {}): Promise<void> => {
      const saved = await unwrap(
        client.PUT('/api/v1/orgs/{org}/me/projects/{project}/follow', {
          params: { path: { org, project } },
          body: input,
        }),
      );
      qc.setQueryData<ProjectFollow[]>(key, (old) => {
        const rest = (old ?? []).filter((f) => f.projectId !== project);
        return [...rest, saved].sort((a, b) => a.projectName.localeCompare(b.projectName));
      });
    },
    remove: async (project: string): Promise<void> => {
      await unwrap(
        client.DELETE('/api/v1/orgs/{org}/me/projects/{project}/follow', {
          params: { path: { org, project } },
        }),
      );
      qc.setQueryData<ProjectFollow[]>(key, (old) => (old ?? []).filter((f) => f.projectId !== project));
    },
  };
}
