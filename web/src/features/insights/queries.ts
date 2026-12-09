import { keepPreviousData, useQueries, useQuery } from '@tanstack/react-query';
import { client, unwrap } from '../../api/client';
import type { paths } from '../../api/schema';
import { keys } from '../../api/keys';
import { useOrgSlug } from '../../api/org';
import { useDisplayFormats } from '../../lib/time';
import { burnupQueries, toApiQuery, type Insights, type InsightsState } from './insightsModel';

/**
 * The route answers JSON, or `text/csv` with `format=csv` (LAUN-426). The page never sends `format`, so the
 * generated union of the two bodies is narrowed to the JSON one here, in one place.
 */
export const insightsJson = (p: Parameters<typeof unwrap>[0]): Promise<Insights> =>
  unwrap(p) as Promise<Insights>;

type Query = NonNullable<paths['/api/v1/orgs/{org}/insights']['get']['parameters']['query']>;

/**
 * One Insights read (LAUN-304). The key holds the whole query, so a change of measure, slice or filter is a new
 * entry; the old chart stays while it loads. The answer is numbers only. It is not under the org's issues key: an
 * issue event does not refetch it (the Refresh button does).
 */
/**
 * The person's own zone for the periods (LAUN-426, decisions-T101 #24): the zone they chose in Preferences. `auto`
 * means the browser's zone for display only, so no zone is sent and the org zone stays (the numbers do not move for a
 * person who never chose one).
 */
function useZoneParam(): Record<string, string> {
  const { timeZone } = useDisplayFormats();
  if (!timeZone || timeZone === 'auto') return {};
  try {
    // A stale value in the browser's storage must not make the whole page a 400: the browser decides if it is a zone.
    new Intl.DateTimeFormat('en', { timeZone });
    return { timeZone };
  } catch {
    return {};
  }
}

export function useInsights(state: InsightsState, enabled = true) {
  const org = useOrgSlug();
  const q = { ...toApiQuery(state), ...useZoneParam() };
  return useQuery({
    enabled,
    queryKey: keys.insights(org, JSON.stringify(q)),
    staleTime: 60_000,
    placeholderData: keepPreviousData,
    queryFn: () =>
      insightsJson(
        client.GET('/api/v1/orgs/{org}/insights', {
          params: { path: { org }, query: q as unknown as Query },
        }),
      ),
  });
}

/** The two reads of the burn-up view (LAUN-426): scope (created) and done (completed), both cumulative. */
export function useBurnup(state: InsightsState, enabled: boolean) {
  const org = useOrgSlug();
  const zone = useZoneParam();
  const { scope: s0, done: d0 } = burnupQueries(state);
  const scope = { ...s0, ...zone };
  const done = { ...d0, ...zone };
  const [a, b] = useQueries({
    queries: [scope, done].map((q) => ({
      queryKey: keys.insights(org, JSON.stringify(q)),
      enabled,
      staleTime: 60_000,
      placeholderData: keepPreviousData,
      queryFn: () =>
        insightsJson(
          client.GET('/api/v1/orgs/{org}/insights', {
            params: { path: { org }, query: q as unknown as Query },
          }),
        ),
    })),
  });
  return { scope: a!, done: b! };
}
