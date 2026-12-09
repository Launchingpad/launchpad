import { useCallback } from 'react';
import { useMutation, useQueries, useQuery, useQueryClient } from '@tanstack/react-query';
import { client, unwrap } from './client';
import { keys } from './keys';
import { useOrgSlug } from './org';
import type { components } from './schema';

// LAUN-271: initiatives (decisions-T99). Reads are for every member; every write is admin scope.

type S = components['schemas'];
export type Initiative = S['Initiative'];
export type InitiativeStatus = S['InitiativeStatus'];
export type InitiativeResource = S['InitiativeResource'];
export type CreateInitiativeInput = S['CreateInitiativeInput'];
export type UpdateInitiativeInput = S['UpdateInitiativeInput'];
export type CreateInitiativeResourceInput = S['CreateInitiativeResourceInput'];
export type UpdateInitiativeResourceInput = S['UpdateInitiativeResourceInput'];
export type InitiativeUpdate = S['InitiativeUpdate'];
export type InitiativeUpdateHealth = S['ProjectUpdateHealth'];
type Project = S['Project'];

const MAX_PAGES = 20;

export const INITIATIVE_STATUSES: readonly InitiativeStatus[] = [
  'proposed',
  'planned',
  'active',
  'completed',
  'canceled',
];
export const INITIATIVE_STATUS_LABEL: Record<InitiativeStatus, string> = {
  proposed: 'Proposed',
  planned: 'Planned',
  active: 'Active',
  completed: 'Completed',
  canceled: 'Canceled',
};

/** Every initiative the caller sees (the list is small, so the page reads all pages and groups in the browser). */
export function useInitiatives(includeArchived = false, enabled = true) {
  const org = useOrgSlug();
  return useQuery({
    queryKey: keys.initiativeList(org, includeArchived),
    queryFn: async () => {
      const items: Initiative[] = [];
      let cursor: string | undefined;
      for (let i = 0; i < MAX_PAGES; i++) {
        const r = await unwrap(
          client.GET('/api/v1/orgs/{org}/initiatives', {
            params: {
              path: { org },
              query: { limit: 50, cursor, includeArchived: includeArchived || undefined },
            },
          }),
        );
        items.push(...r.items);
        if (!r.nextCursor) break;
        cursor = r.nextCursor;
      }
      return items;
    },
    staleTime: 30_000,
    enabled,
  });
}

/** The initiatives (visible to the caller) that hold a project (LAUN-387). */
export function useProjectInitiatives(projectId: string) {
  const org = useOrgSlug();
  return useQuery({
    queryKey: keys.initiativesOfProject(org, projectId),
    queryFn: async () => {
      const r = await unwrap(
        client.GET('/api/v1/orgs/{org}/initiatives', {
          params: { path: { org }, query: { project: projectId, limit: 50 } },
        }),
      );
      return r.items;
    },
    staleTime: 30_000,
  });
}

export function useInitiative(id: string) {
  const org = useOrgSlug();
  return useQuery({
    queryKey: keys.initiative(org, id),
    queryFn: () =>
      unwrap(
        client.GET('/api/v1/orgs/{org}/initiatives/{initiative}', {
          params: { path: { org, initiative: id } },
        }),
      ),
    retry: false,
  });
}

/**
 * The visible, not archived projects of an initiative and of its visible sub-initiatives (the server hides the
 * others); `direct` keeps only the projects linked to the initiative itself (LAUN-273).
 */
export function useInitiativeProjects(id: string, direct = false, enabled = true) {
  const org = useOrgSlug();
  return useQuery({
    enabled,
    queryKey: keys.initiativeProjects(org, id, direct),
    queryFn: async () => {
      const items: Project[] = [];
      let cursor: string | undefined;
      for (let i = 0; i < MAX_PAGES; i++) {
        const r = await unwrap(
          client.GET('/api/v1/orgs/{org}/initiatives/{initiative}/projects', {
            params: {
              path: { org, initiative: id },
              query: { limit: 50, cursor, initiativeDirect: direct || undefined },
            },
          }),
        );
        items.push(...r.items);
        if (!r.nextCursor) break;
        cursor = r.nextCursor;
      }
      return items;
    },
    retry: false,
  });
}

export function useInitiativeResources(id: string) {
  const org = useOrgSlug();
  return useQuery({
    queryKey: keys.initiativeResources(org, id),
    queryFn: () =>
      unwrap(
        client.GET('/api/v1/orgs/{org}/initiatives/{initiative}/resources', {
          params: { path: { org, initiative: id } },
        }),
      ),
    select: (r) => r.items,
    retry: false,
  });
}

/** Also on error: the page must show what the server holds. */
function useRefresh() {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return () => qc.invalidateQueries({ queryKey: keys.initiatives(org) });
}

export function useCreateInitiative() {
  const org = useOrgSlug();
  const refresh = useRefresh();
  return useMutation({
    mutationFn: ({ body, key }: { body: CreateInitiativeInput; key?: string }) =>
      unwrap(
        client.POST('/api/v1/orgs/{org}/initiatives', {
          params: { path: { org }, header: key ? { 'Idempotency-Key': key } : undefined },
          body,
        }),
      ),
    onSettled: refresh,
  });
}

export function useUpdateInitiative(id: string) {
  const org = useOrgSlug();
  const refresh = useRefresh();
  return useMutation({
    mutationFn: (body: UpdateInitiativeInput) =>
      unwrap(
        client.PATCH('/api/v1/orgs/{org}/initiatives/{initiative}', {
          params: { path: { org, initiative: id } },
          body,
        }),
      ),
    onSettled: refresh,
  });
}

export function useDeleteInitiative(id: string) {
  const org = useOrgSlug();
  const refresh = useRefresh();
  return useMutation({
    mutationFn: () =>
      unwrap(
        client.DELETE('/api/v1/orgs/{org}/initiatives/{initiative}', {
          params: { path: { org, initiative: id } },
        }),
      ),
    onSettled: refresh,
  });
}

export function useCreateInitiativeResource(id: string) {
  const org = useOrgSlug();
  const refresh = useRefresh();
  return useMutation({
    mutationFn: ({ body, key }: { body: CreateInitiativeResourceInput; key?: string }) =>
      unwrap(
        client.POST('/api/v1/orgs/{org}/initiatives/{initiative}/resources', {
          params: { path: { org, initiative: id }, header: key ? { 'Idempotency-Key': key } : undefined },
          body,
        }),
      ),
    onSettled: refresh,
  });
}

export function useUpdateInitiativeResource(id: string) {
  const org = useOrgSlug();
  const refresh = useRefresh();
  return useMutation({
    mutationFn: ({ resource, body }: { resource: string; body: UpdateInitiativeResourceInput }) =>
      unwrap(
        client.PATCH('/api/v1/orgs/{org}/initiatives/{initiative}/resources/{resource}', {
          params: { path: { org, initiative: id, resource } },
          body,
        }),
      ),
    onSettled: refresh,
  });
}

export function useDeleteInitiativeResource(id: string) {
  const org = useOrgSlug();
  const refresh = useRefresh();
  return useMutation({
    mutationFn: (resource: string) =>
      unwrap(
        client.DELETE('/api/v1/orgs/{org}/initiatives/{initiative}/resources/{resource}', {
          params: { path: { org, initiative: id, resource } },
        }),
      ),
    onSettled: refresh,
  });
}

/** LAUN-272: an initiative's updates, newest first (every page up to a cap). */
export function useInitiativeUpdates(id: string) {
  const org = useOrgSlug();
  return useQuery({
    queryKey: keys.initiativeUpdates(org, id),
    queryFn: async () => {
      const items: InitiativeUpdate[] = [];
      let cursor: string | undefined;
      for (let i = 0; i < MAX_PAGES; i++) {
        const r = await unwrap(
          client.GET('/api/v1/orgs/{org}/initiatives/{initiative}/updates', {
            params: { path: { org, initiative: id }, query: { limit: 50, cursor } },
          }),
        );
        items.push(...r.items);
        if (!r.nextCursor) break;
        cursor = r.nextCursor;
      }
      return items;
    },
    retry: false,
  });
}

/** Post an update. One Idempotency-Key per attempt: an update is permanent. */
export function useCreateInitiativeUpdate(id: string) {
  const org = useOrgSlug();
  const refresh = useRefresh();
  return useMutation({
    mutationFn: ({ body, key }: { body: S['CreateInitiativeUpdateInput']; key: string }) =>
      unwrap(
        client.POST('/api/v1/orgs/{org}/initiatives/{initiative}/updates', {
          params: { path: { org, initiative: id }, header: { 'Idempotency-Key': key } },
          body,
        }),
      ),
    onSuccess: refresh,
  });
}

/** Edit an update (its author only). Sends only the fields that changed. */
export function useEditInitiativeUpdate(id: string) {
  const org = useOrgSlug();
  const refresh = useRefresh();
  return useMutation({
    mutationFn: ({ update, body }: { update: string; body: S['EditInitiativeUpdateInput'] }) =>
      unwrap(
        client.PATCH('/api/v1/orgs/{org}/initiatives/{initiative}/updates/{update}', {
          params: { path: { org, initiative: id, update } },
          body,
        }),
      ),
    onSuccess: refresh,
  });
}

/** Delete an update (its author, or an org admin with an admin token). */
export function useDeleteInitiativeUpdate(id: string) {
  const org = useOrgSlug();
  const refresh = useRefresh();
  return useMutation({
    mutationFn: (update: string) =>
      unwrap(
        client.DELETE('/api/v1/orgs/{org}/initiatives/{initiative}/updates/{update}', {
          params: { path: { org, initiative: id, update } },
        }),
      ),
    onSuccess: refresh,
  });
}

export interface InitiativesByProject {
  /** Project id to its initiatives, in list order. */
  map: Map<string, { id: string; name: string }[]>;
  /** The list or an initiative's projects are still loading. */
  pending: boolean;
  /** Any read failed: the map would be partial, so the caller must not group by it. */
  failed: boolean;
}

const NO_INITIATIVES: Initiative[] = [];

/**
 * LAUN-369: project id to its initiatives (list order), for the timeline's Initiative grouping. Reads the initiative list
 * and the visible projects of each, only while `enabled` (nothing is fetched otherwise). The server hides what the
 * caller cannot see.
 */
export function useInitiativesByProject(enabled: boolean): InitiativesByProject {
  const org = useOrgSlug();
  const list = useInitiatives(false, enabled);
  const initiatives = enabled ? (list.data ?? NO_INITIATIVES) : NO_INITIATIVES;
  // A stable combine, so the result is reused while the query results do not change.
  const combine = useCallback(
    (rs: { data: Project[] | undefined; isPending: boolean; isError: boolean }[]) => {
      const map = new Map<string, { id: string; name: string }[]>();
      rs.forEach((r, idx) => {
        const ini = initiatives[idx];
        if (!ini) return;
        for (const p of r.data ?? [])
          map.set(p.id, [...(map.get(p.id) ?? []), { id: ini.id, name: ini.name }]);
      });
      return {
        map,
        pending: rs.some((r) => r.isPending),
        failed: rs.some((r) => r.isError),
      };
    },
    [initiatives],
  );
  const res = useQueries({
    queries: initiatives.map((i) => ({
      // Direct links only: a project is grouped under the initiative it is linked to, not under its parents (LAUN-273).
      queryKey: keys.initiativeProjects(org, i.id, true),
      queryFn: async () => {
        const items: Project[] = [];
        let cursor: string | undefined;
        for (let n = 0; n < MAX_PAGES; n++) {
          const r = await unwrap(
            client.GET('/api/v1/orgs/{org}/initiatives/{initiative}/projects', {
              params: {
                path: { org, initiative: i.id },
                query: { limit: 50, cursor, initiativeDirect: true },
              },
            }),
          );
          items.push(...r.items);
          if (!r.nextCursor) break;
          cursor = r.nextCursor;
        }
        return items;
      },
      retry: false,
    })),
    combine,
  });
  return {
    map: res.map,
    pending: enabled && (list.isPending || res.pending),
    failed: enabled && (list.isError || res.failed),
  };
}
