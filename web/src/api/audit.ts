import { useInfiniteQuery, useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { client, unwrap } from './client';
import { keys } from './keys';
import { useOrgSlug } from './org';

// LAUN-321 (docs/internal/decisions-T89-audit-log.md): the audit log of Settings, Audit log. Org admins only.
// A row holds ids and fixed words; the page never shows a value from a payload.

export interface AuditFilters {
  actor: string;
  action: string;
  /** A day, `YYYY-MM-DD`, or ''. The server takes RFC 3339; the page sends local midnight. */
  from: string;
  to: string;
}

const dayStart = (d: string) => new Date(`${d}T00:00:00`).toISOString();
/** `to` is exclusive: the end of the chosen day is the start of the next one. */
const dayAfter = (d: string) => {
  const t = new Date(`${d}T00:00:00`);
  t.setDate(t.getDate() + 1);
  return t.toISOString();
};

export function useAuditLog(f: AuditFilters) {
  const org = useOrgSlug();
  return useInfiniteQuery({
    queryKey: [...keys.audit(org), 'log', f],
    initialPageParam: '',
    queryFn: ({ pageParam }) =>
      unwrap(
        client.GET('/api/v1/orgs/{org}/audit-log', {
          params: {
            path: { org },
            query: {
              ...(f.actor ? { actor: f.actor } : {}),
              ...(f.action ? { action: f.action } : {}),
              ...(f.from ? { from: dayStart(f.from) } : {}),
              ...(f.to ? { to: dayAfter(f.to) } : {}),
              ...(pageParam ? { cursor: pageParam } : {}),
              limit: 50,
            },
          },
        }),
      ),
    getNextPageParam: (last) => last.nextCursor ?? undefined,
    staleTime: 0,
    retry: false,
  });
}

/** The query string of the filters, as the list and the CSV export both take it. */
function filterQuery(f: AuditFilters): URLSearchParams {
  const q = new URLSearchParams();
  if (f.actor) q.set('actor', f.actor);
  if (f.action) q.set('action', f.action);
  if (f.from) q.set('from', dayStart(f.from));
  if (f.to) q.set('to', dayAfter(f.to));
  return q;
}

/** The CSV rows of the org log at most (LAUN-373, decisions-T126 #5); the server cuts the file at this number. */
export const AUDIT_EXPORT_MAX = 10000;

/**
 * The CSV export of the org log (LAUN-373, decisions-T126 #5). A fetch, not a link, so a refusal or a network error
 * reaches the page as an ApiError and not as a file that holds an error. It carries the same filters as the list.
 * The page saves the answer as a file.
 */
export async function downloadAuditCsv(org: string, f: AuditFilters): Promise<void> {
  const q = filterQuery(f);
  const blob = (await unwrap(
    client.GET('/api/v1/orgs/{org}/audit-log/export', {
      params: {
        path: { org },
        query: {
          ...(f.actor ? { actor: f.actor } : {}),
          ...(f.action ? { action: f.action } : {}),
          ...(q.get('from') ? { from: q.get('from') as string } : {}),
          ...(q.get('to') ? { to: q.get('to') as string } : {}),
        },
      },
      parseAs: 'blob',
    }),
  )) as unknown as Blob;
  const url = URL.createObjectURL(blob);
  const a = document.createElement('a');
  a.href = url;
  a.download = 'audit-log.csv';
  a.rel = 'noopener';
  a.style.display = 'none';
  document.body.appendChild(a);
  a.click();
  a.remove();
  URL.revokeObjectURL(url);
}

/** The install-level log for platform admins (LAUN-373, decisions-T126 #3). `actor` is a username or a user id. */
export function usePlatformAuditLog(f: AuditFilters) {
  return useInfiniteQuery({
    queryKey: ['platform', 'audit', f],
    initialPageParam: '',
    queryFn: ({ pageParam }) =>
      unwrap(
        client.GET('/api/v1/platform/audit-log', {
          params: {
            query: {
              ...(f.actor ? { actor: f.actor } : {}),
              ...(f.action ? { action: f.action } : {}),
              ...(f.from ? { from: dayStart(f.from) } : {}),
              ...(f.to ? { to: dayAfter(f.to) } : {}),
              ...(pageParam ? { cursor: pageParam } : {}),
              limit: 50,
            },
          },
        }),
      ),
    getNextPageParam: (last) => last.nextCursor ?? undefined,
    staleTime: 0,
    retry: false,
  });
}

export function useAuditSettings() {
  const org = useOrgSlug();
  return useQuery({
    queryKey: [...keys.audit(org), 'settings'],
    queryFn: () => unwrap(client.GET('/api/v1/orgs/{org}/audit-log/settings', { params: { path: { org } } })),
    staleTime: 0,
    retry: false,
  });
}

export function useSaveAuditSettings() {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    mutationFn: (retentionDays: number) =>
      unwrap(
        client.PUT('/api/v1/orgs/{org}/audit-log/settings', {
          params: { path: { org } },
          body: { retentionDays },
        }),
      ),
    // The change is a row of the log too, and the log hides rows past the new retention.
    onSettled: () => qc.invalidateQueries({ queryKey: keys.audit(org) }),
  });
}
