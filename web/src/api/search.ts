import { keepPreviousData, useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { client, unwrap } from './client';
import { keys } from './keys';
import { useOrgSlug } from './org';
import { parseSearchShortcuts } from '../lib/searchShortcuts';
import type { RecentInput, SearchHit } from './types';

/**
 * LAUN-371 (decisions-T123): GET /search for the Cmd+K palette. Issues and projects only: the app has no page for a
 * document yet, so a document hit would be a dead row. `team` is a team key; empty searches every team the person sees.
 */
export function useSearch(text: string, team = '') {
  const org = useOrgSlug();
  // LAUN-372: @team:, @state: and @user: in the text become parameters (decisions-T91 #20).
  const sc = parseSearchShortcuts(text);
  const t = sc.text;
  const teamKey = sc.team ?? team;
  const extra = [sc.state, sc.assignee].join('|');
  return useQuery<SearchHit[]>({
    queryKey: [...keys.search(org, t, teamKey), extra] as const,
    enabled: t.length > 0 && t.length <= 200,
    queryFn: ({ signal }) =>
      unwrap(
        client.GET('/api/v1/orgs/{org}/search', {
          signal,
          params: {
            path: { org },
            query: {
              q: t,
              type: 'issue,project',
              limit: 10,
              ...(teamKey ? { team: teamKey } : {}),
              ...(sc.state ? { state: sc.state } : {}),
              ...(sc.assignee ? { assignee: sc.assignee } : {}),
            },
          },
        }),
      ).then((r): SearchHit[] => r.items),
    staleTime: 10_000,
    retry: false,
    // The list stays while the next text is fetched, so the rows do not flicker (LAUN-371 review).
    placeholderData: keepPreviousData,
  });
}

/** The caller's recent searches and recently opened issues (private; the server leaves out hidden issues). */
export function useRecents(enabled = true) {
  const org = useOrgSlug();
  return useQuery({
    queryKey: keys.searchRecents(org),
    enabled,
    queryFn: () => unwrap(client.GET('/api/v1/orgs/{org}/me/search-recents', { params: { path: { org } } })),
    staleTime: 30_000,
    retry: false,
  });
}

/** Remember a search text or an opened issue. Fire and forget: a failure changes nothing the person sees. */
export function useRecordRecent() {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    mutationFn: (body: RecentInput) =>
      unwrap(client.POST('/api/v1/orgs/{org}/me/search-recents', { params: { path: { org } }, body })),
    onSettled: () => qc.invalidateQueries({ queryKey: keys.searchRecents(org) }),
  });
}

export function useClearRecents() {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    mutationFn: () =>
      unwrap(client.DELETE('/api/v1/orgs/{org}/me/search-recents', { params: { path: { org } } })),
    onSettled: () => qc.invalidateQueries({ queryKey: keys.searchRecents(org) }),
  });
}
