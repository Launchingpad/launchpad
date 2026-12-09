import { useInfiniteQuery, useQuery, useQueryClient } from '@tanstack/react-query';
import { client, unwrap } from './client';
import { keys } from './keys';
import { useOrgSlug } from './org';
import type { PulseCadence, PulseSettings } from './types';

// Pulse (LAUN-296, decisions-T87). The server decides what the feed holds and what the summary says; this only
// reads pages and writes the person's own two choices (cadence, sidebar), the seen mark and the org default.

export type PulseTab = 'for_me' | 'popular' | 'recent';
export const PULSE_TABS: { tab: PulseTab; label: string }[] = [
  { tab: 'for_me', label: 'For me' },
  { tab: 'popular', label: 'Popular' },
  { tab: 'recent', label: 'Recent' },
];
const PAGE = 30;

/** One tab of the feed, newest or most reacted first. */
export function usePulse(tab: PulseTab) {
  const org = useOrgSlug();
  return useInfiniteQuery({
    queryKey: keys.pulse(org, tab),
    initialPageParam: undefined as string | undefined,
    queryFn: ({ pageParam }) =>
      unwrap(
        client.GET('/api/v1/orgs/{org}/pulse', {
          params: { path: { org }, query: { tab, limit: PAGE, cursor: pageParam } },
        }),
      ),
    getNextPageParam: (last) => last.nextCursor ?? undefined,
    staleTime: 0,
    retry: false,
  });
}

/** The caller's settings and unseen count. No retry: a 403 (an agent token) means "no Pulse". */
export function usePulseSettings() {
  const org = useOrgSlug();
  return useQuery({
    queryKey: keys.pulseSettings(org),
    queryFn: () => unwrap(client.GET('/api/v1/orgs/{org}/me/pulse', { params: { path: { org } } })),
    retry: false,
    refetchOnWindowFocus: false,
  });
}

/** The writes. Each reply is the new settings and replaces the cache. */
export function usePulseWrites() {
  const org = useOrgSlug();
  const qc = useQueryClient();
  const key = keys.pulseSettings(org);
  const put = (s: PulseSettings): void => {
    qc.setQueryData<PulseSettings>(key, s);
  };
  return {
    save: async (input: { cadence?: PulseCadence | null; sidebar?: PulseSettings['sidebar'] }) =>
      put(
        await unwrap(client.PUT('/api/v1/orgs/{org}/me/pulse', { params: { path: { org } }, body: input })),
      ),
    setDefault: async (input: { cadence?: PulseCadence; dueHour?: number }) =>
      put(
        await unwrap(
          client.PUT('/api/v1/orgs/{org}/pulse/default', { params: { path: { org } }, body: input }),
        ),
      ),
    markSeen: async () => {
      await unwrap(client.POST('/api/v1/orgs/{org}/me/pulse/seen', { params: { path: { org } } }));
      qc.setQueryData<PulseSettings>(key, (old) => (old ? { ...old, unseen: 0 } : old));
      // A settings read that was in flight (a deep link) or an empty cache would show the old count: read again.
      await qc.invalidateQueries({ queryKey: key });
    },
  };
}
