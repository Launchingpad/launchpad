import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { client, unwrap } from './client';
import { keys } from './keys';
import { useOrgSlug } from './org';
import type { Favorite, FavoriteKind } from './types';
import type { components } from './schema';

// LAUN-252 (decisions-T53-favorites.md): the caller's own favorites, projects and teams. Private rows, no event.
// A favorite of a hidden project or team is not in the list; the access event refetches it.

type FavoriteList = components['schemas']['FavoriteList'];

/** The list, in the caller's order. A failure (an old server, no access) reads as no favorites. */
export function useFavorites() {
  const org = useOrgSlug();
  return useQuery({
    queryKey: keys.favorites(org),
    queryFn: () => unwrap(client.GET('/api/v1/orgs/{org}/me/favorites', { params: { path: { org } } })),
    select: (r) => r.items,
    retry: false,
    staleTime: 30_000,
  });
}

/** The favorite of one project or team, if any. */
export function useFavoriteOf(kind: FavoriteKind, targetId: string | undefined): Favorite | undefined {
  const list = useFavorites();
  return targetId ? list.data?.find((f) => f.kind === kind && f.targetId === targetId) : undefined;
}

export function useAddFavorite() {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    mutationFn: (body: { kind: FavoriteKind; targetId: string }) =>
      unwrap(client.POST('/api/v1/orgs/{org}/me/favorites', { params: { path: { org } }, body })),
    onSettled: () => qc.invalidateQueries({ queryKey: keys.favorites(org) }),
  });
}

export function useRemoveFavorite() {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    mutationFn: (id: string) =>
      unwrap(
        client.DELETE('/api/v1/orgs/{org}/me/favorites/{favorite}', {
          params: { path: { org, favorite: id } },
        }),
      ),
    onMutate: async (id) => {
      await qc.cancelQueries({ queryKey: keys.favorites(org) });
      qc.setQueryData<FavoriteList>(keys.favorites(org), (old) =>
        old ? { ...old, items: old.items.filter((f) => f.id !== id) } : old,
      );
    },
    onSettled: () => qc.invalidateQueries({ queryKey: keys.favorites(org) }),
  });
}

/** Move one id to a new place in a list. Pure, so the drag and the keyboard share it. */
export function moveId(ids: string[], from: number, to: number): string[] {
  if (from === to || from < 0 || to < 0 || from >= ids.length || to >= ids.length) return ids;
  const out = ids.slice();
  const [x] = out.splice(from, 1);
  out.splice(to, 0, x!);
  return out;
}

/** Set the order: the list changes at once, and the server's answer (or a refetch on error) settles it. */
export function useOrderFavorites() {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    mutationFn: (ids: string[]) =>
      unwrap(
        client.PUT('/api/v1/orgs/{org}/me/favorites/order', { params: { path: { org } }, body: { ids } }),
      ),
    onMutate: async (ids) => {
      await qc.cancelQueries({ queryKey: keys.favorites(org) });
      qc.setQueryData<FavoriteList>(keys.favorites(org), (old) => {
        if (!old) return old;
        const byId = new Map(old.items.map((f) => [f.id, f]));
        const first = ids.flatMap((i) => byId.get(i) ?? []);
        return { ...old, items: [...first, ...old.items.filter((f) => !ids.includes(f.id))] };
      });
    },
    onSuccess: (data) => qc.setQueryData(keys.favorites(org), data),
    onError: () => qc.invalidateQueries({ queryKey: keys.favorites(org) }),
  });
}
