import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { client, unwrap } from '../../api/client';
import { keys } from '../../api/keys';
import { useOrgSlug } from '../../api/org';
import type { SavedView, SavedViewInput, SavedViewPatch } from '../../api/types';
import { uuid } from '../../lib/uuid';

/** LAUN-253: the caller's personal views and every workspace view (decisions-T58-views.md). */
export function useSavedViews() {
  const org = useOrgSlug();
  return useQuery({
    queryKey: keys.savedViews(org),
    queryFn: async () =>
      (await unwrap(client.GET('/api/v1/orgs/{org}/views', { params: { path: { org } } }))).items,
    staleTime: 30_000,
  });
}

export function useSavedView(id: string) {
  const org = useOrgSlug();
  return useQuery({
    queryKey: [...keys.savedViews(org), id] as const,
    queryFn: () =>
      unwrap(client.GET('/api/v1/orgs/{org}/views/{view}', { params: { path: { org, view: id } } })),
    staleTime: 30_000,
    retry: false,
  });
}

/** Every write refetches the list and the one view (a workspace change also arrives on the feed). */
function useRefresh() {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return () => qc.invalidateQueries({ queryKey: keys.savedViews(org) });
}

export function useCreateView() {
  const org = useOrgSlug();
  const refresh = useRefresh();
  return useMutation({
    mutationFn: (body: SavedViewInput): Promise<SavedView> =>
      unwrap(
        client.POST('/api/v1/orgs/{org}/views', {
          params: { path: { org }, header: { 'Idempotency-Key': uuid() } },
          body,
        }),
      ),
    onSuccess: () => void refresh(),
  });
}

export function useUpdateView(id: string) {
  const org = useOrgSlug();
  const refresh = useRefresh();
  return useMutation({
    mutationFn: (body: SavedViewPatch): Promise<SavedView> =>
      unwrap(client.PATCH('/api/v1/orgs/{org}/views/{view}', { params: { path: { org, view: id } }, body })),
    onSuccess: () => void refresh(),
  });
}

export function useDeleteView(id: string) {
  const org = useOrgSlug();
  const qc = useQueryClient();
  return useMutation({
    mutationFn: () =>
      unwrap(client.DELETE('/api/v1/orgs/{org}/views/{view}', { params: { path: { org, view: id } } })),
    onSuccess: () => {
      // Drop the deleted view's own query first: refetching it would answer 404 while the page is still mounted.
      qc.removeQueries({ queryKey: [...keys.savedViews(org), id], exact: true });
      void qc.invalidateQueries({ queryKey: keys.savedViews(org), exact: true });
    },
  });
}
