import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { client, unwrap } from '../../api/client';
import { keys } from '../../api/keys';
import { useOrgSlug } from '../../api/org';
import type { components } from '../../api/schema';
import { uuid } from '../../lib/uuid';

export type ProjectResource = components['schemas']['ProjectResource'];

/** The most links one project holds (the server cap, LAUN-276). */
export const MAX_RESOURCES = 20;

/** A project's external links, in order. Not paged: the cap is 20. */
export function useProjectResources(projectId: string) {
  const org = useOrgSlug();
  return useQuery({
    queryKey: keys.projectResources(org, projectId),
    queryFn: async () =>
      (
        await unwrap(
          client.GET('/api/v1/orgs/{org}/projects/{project}/resources', {
            params: { path: { org, project: projectId } },
          }),
        )
      ).items,
    staleTime: 30_000,
  });
}

/** Add, edit, remove and reorder. Each refetches the list; the change feed does the same for other tabs. */
export function useProjectResourceActions(projectId: string) {
  const qc = useQueryClient();
  const org = useOrgSlug();
  const path = { org, project: projectId };
  // Returned from onSuccess, so a mutation stays pending until the list is refetched (focus and the next click read it).
  const done = () => qc.invalidateQueries({ queryKey: keys.projectResources(org, projectId) });
  const add = useMutation({
    mutationFn: (body: components['schemas']['CreateProjectResourceInput']) =>
      unwrap(
        client.POST('/api/v1/orgs/{org}/projects/{project}/resources', {
          params: { path, header: { 'Idempotency-Key': uuid() } },
          body,
        }),
      ),
    onSuccess: done,
  });
  const edit = useMutation({
    mutationFn: ({ id, body }: { id: string; body: components['schemas']['UpdateProjectResourceInput'] }) =>
      unwrap(
        client.PATCH('/api/v1/orgs/{org}/projects/{project}/resources/{resource}', {
          params: { path: { ...path, resource: id } },
          body,
        }),
      ),
    onSuccess: done,
  });
  const remove = useMutation({
    mutationFn: (id: string) =>
      unwrap(
        client.DELETE('/api/v1/orgs/{org}/projects/{project}/resources/{resource}', {
          params: { path: { ...path, resource: id } },
        }),
      ),
    onSuccess: done,
  });
  const reorder = useMutation({
    mutationFn: (ids: string[]) =>
      unwrap(
        client.PUT('/api/v1/orgs/{org}/projects/{project}/resources/order', {
          params: { path },
          body: { ids },
        }),
      ),
    // Write the answer into the cache first: the next click computes its order from it, not from the old list.
    onSuccess: (r) => {
      qc.setQueryData(keys.projectResources(org, projectId), r.items);
      return done();
    },
  });
  return { add, edit, remove, reorder };
}
