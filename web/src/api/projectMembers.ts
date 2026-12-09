import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { client, unwrap } from './client';
import { keys } from './keys';
import { useOrgSlug } from './org';
import type { ProjectMember } from './types';

// Project members (LAUN-357, decisions-T114). Membership grants no access: the server answers 404 for a project the
// person cannot see, and this only reads and writes the list.

/** The members of one project, oldest first. */
export function useProjectMembers(project: string) {
  const org = useOrgSlug();
  return useQuery({
    queryKey: keys.projectMembers(org, project),
    queryFn: async () =>
      (
        await unwrap(
          client.GET('/api/v1/orgs/{org}/projects/{project}/members', { params: { path: { org, project } } }),
        )
      ).items,
    staleTime: 30_000,
  });
}

/** Add (`user` is a username or `me`) or remove (`user` is a user id) a member; the list and the follows refetch. */
export function useProjectMemberWrites(project: string) {
  const org = useOrgSlug();
  const qc = useQueryClient();
  const refresh = () => {
    void qc.invalidateQueries({ queryKey: keys.projectMembers(org, project) });
    void qc.invalidateQueries({ queryKey: keys.projectFollows(org) });
    void qc.invalidateQueries({ queryKey: keys.myProjects(org) });
  };
  const add = useMutation({
    mutationFn: (user: string): Promise<ProjectMember> =>
      unwrap(
        client.POST('/api/v1/orgs/{org}/projects/{project}/members', {
          params: { path: { org, project } },
          body: { user },
        }),
      ),
    onSettled: refresh,
  });
  const remove = useMutation({
    mutationFn: (user: string) =>
      unwrap(
        client.DELETE('/api/v1/orgs/{org}/projects/{project}/members/{user}', {
          params: { path: { org, project, user } },
        }),
      ),
    onSettled: refresh,
  });
  return { add, remove };
}

/** The ids of the projects the caller is a member of (`GET /projects?member=me`); the project list's "My projects". */
export function useMyProjectIds(enabled: boolean) {
  const org = useOrgSlug();
  return useQuery({
    queryKey: keys.myProjects(org),
    enabled,
    queryFn: async () => {
      const ids: string[] = [];
      let cursor: string | undefined;
      for (let i = 0; i < 20; i++) {
        const r = await unwrap(
          client.GET('/api/v1/orgs/{org}/projects', {
            params: { path: { org }, query: { member: 'me', limit: 100, cursor } },
          }),
        );
        ids.push(...r.items.map((p) => p.id));
        if (!r.nextCursor) break;
        cursor = r.nextCursor;
      }
      return new Set(ids);
    },
    staleTime: 30_000,
  });
}
