import { useMemo } from 'react';
import { useQueries } from '@tanstack/react-query';
import { fetchCycles } from '../../api/queries';
import { keys } from '../../api/keys';
import { useOrgSlug } from '../../api/org';
import type { Issue } from '../../api/types';
import { noLookups, type GroupLookups } from './displayOptions';

/**
 * At most this many teams or projects are looked up for one page: a bound on the requests. A group beyond the
 * bound, or whose lookup failed, shows a header with the end of its id (see `extraGroups`), never a shared name.
 */
export const MAX_LOOKUPS = 30;

/**
 * LAUN-365: the cycle names for "group by Cycle". An issue holds only the
 * id, so one request per team on the page, and only while that grouping is on.
 * The queries share their keys with the cycle pages, so a page that already loaded them costs nothing.
 */
export function useGroupLookups(issues: Issue[], kind: string | undefined): GroupLookups {
  const org = useOrgSlug();
  const teams = useMemo(
    () =>
      kind === 'cycle'
        ? [...new Set(issues.filter((i) => i.cycleId).map((i) => i.team.key))].slice(0, MAX_LOOKUPS)
        : [],
    [issues, kind],
  );
  const cycleQs = useQueries({
    queries: teams.map((t) => ({
      queryKey: keys.cycles(org, t),
      queryFn: () => fetchCycles(org, t),
      staleTime: 60_000,
    })),
  });
  // Rebuilt only when a query's data changed (its time of update), not on every render.
  const stamp = cycleQs.map((q) => q.dataUpdatedAt).join(',');
  return useMemo(() => {
    if (kind !== 'cycle') return noLookups;
    const cycles = new Map<string, { name: string; team: string; number: number }>();
    for (const q of cycleQs)
      for (const c of q.data ?? [])
        cycles.set(c.id, { name: c.name ?? `Cycle ${c.number}`, team: c.team.key, number: c.number });
    return { cycles };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [kind, stamp]);
}
