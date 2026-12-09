import { keepPreviousData, useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { client, unwrap } from '../../api/client';
import type { paths } from '../../api/schema';
import { keys } from '../../api/keys';
import { useOrgSlug } from '../../api/org';
import { insightsJson } from '../insights/queries';
import type {
  Dashboard,
  DashboardInput,
  DashboardPatch,
  DashboardWidgetInput,
  DashboardWidgetPatch,
} from '../../api/types';
import { ApiError, errorMessage } from '../../api/errors';
import { uuid } from '../../lib/uuid';

/** A message for a failed dashboard write: the workspace-dashboard refusal points to a team dashboard. */
export function dashboardError(err: unknown): string {
  if (err instanceof ApiError && err.status === 400 && /org dashboard/i.test(err.message))
    return 'A workspace dashboard cannot filter by team, product, project, cycle, parent or an id. Make it a team dashboard to use those filters.';
  return errorMessage(err);
}

type InsightsQuery = NonNullable<paths['/api/v1/orgs/{org}/insights']['get']['parameters']['query']>;

/** LAUN-305: the dashboards the caller may read (decisions-T120-dashboards.md). */
export function useDashboards() {
  const org = useOrgSlug();
  return useQuery({
    queryKey: keys.dashboards(org),
    queryFn: async () =>
      (await unwrap(client.GET('/api/v1/orgs/{org}/dashboards', { params: { path: { org } } }))).items,
    staleTime: 30_000,
  });
}

export function useDashboard(id: string) {
  const org = useOrgSlug();
  return useQuery({
    queryKey: [...keys.dashboards(org), id] as const,
    queryFn: () =>
      unwrap(
        client.GET('/api/v1/orgs/{org}/dashboards/{dashboard}', { params: { path: { org, dashboard: id } } }),
      ),
    staleTime: 30_000,
    retry: false,
  });
}

/**
 * One widget run. The server hands the resolved query (the widget's own filters with the dashboard's applied);
 * the read goes to GET /insights as the viewer, so the numbers are the viewer's. The key holds the query.
 */
export function useWidgetRun(resolvedQuery: string, enabled = true) {
  const org = useOrgSlug();
  const q = Object.fromEntries(new URLSearchParams(resolvedQuery));
  return useQuery({
    queryKey: keys.insights(org, resolvedQuery),
    staleTime: 60_000,
    placeholderData: keepPreviousData,
    retry: false,
    enabled,
    queryFn: () =>
      insightsJson(
        client.GET('/api/v1/orgs/{org}/insights', {
          params: { path: { org }, query: q as unknown as InsightsQuery },
        }),
      ),
  });
}

function useRefresh() {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return () => qc.invalidateQueries({ queryKey: keys.dashboards(org) });
}

export function useCreateDashboard() {
  const org = useOrgSlug();
  const refresh = useRefresh();
  return useMutation({
    mutationFn: (body: DashboardInput): Promise<Dashboard> =>
      unwrap(
        client.POST('/api/v1/orgs/{org}/dashboards', {
          params: { path: { org }, header: { 'Idempotency-Key': uuid() } },
          body,
        }),
      ),
    onSuccess: () => void refresh(),
  });
}

export function useUpdateDashboard(id: string) {
  const org = useOrgSlug();
  const refresh = useRefresh();
  return useMutation({
    mutationFn: (body: DashboardPatch): Promise<Dashboard> =>
      unwrap(
        client.PATCH('/api/v1/orgs/{org}/dashboards/{dashboard}', {
          params: { path: { org, dashboard: id } },
          body,
        }),
      ),
    onSuccess: () => void refresh(),
  });
}

export function useDeleteDashboard(id: string) {
  const org = useOrgSlug();
  const qc = useQueryClient();
  return useMutation({
    mutationFn: () =>
      unwrap(
        client.DELETE('/api/v1/orgs/{org}/dashboards/{dashboard}', {
          params: { path: { org, dashboard: id } },
        }),
      ),
    onSuccess: () => {
      qc.removeQueries({ queryKey: [...keys.dashboards(org), id], exact: true });
      void qc.invalidateQueries({ queryKey: keys.dashboards(org), exact: true });
    },
  });
}

/** Add a saved insight to a dashboard (the id is a variable: "Add to dashboard" picks one). */
export function useAddWidget() {
  const org = useOrgSlug();
  const refresh = useRefresh();
  return useMutation({
    mutationFn: (v: { dashboard: string; body: DashboardWidgetInput }): Promise<Dashboard> =>
      unwrap(
        client.POST('/api/v1/orgs/{org}/dashboards/{dashboard}/widgets', {
          params: { path: { org, dashboard: v.dashboard }, header: { 'Idempotency-Key': uuid() } },
          body: v.body,
        }),
      ),
    onSuccess: () => void refresh(),
  });
}

export function useUpdateWidget(dashboard: string) {
  const org = useOrgSlug();
  const refresh = useRefresh();
  return useMutation({
    mutationFn: (v: { widget: string; body: DashboardWidgetPatch }): Promise<Dashboard> =>
      unwrap(
        client.PATCH('/api/v1/orgs/{org}/dashboards/{dashboard}/widgets/{widget}', {
          params: { path: { org, dashboard, widget: v.widget } },
          body: v.body,
        }),
      ),
    onSuccess: () => void refresh(),
  });
}

export function useDeleteWidget(dashboard: string) {
  const org = useOrgSlug();
  const refresh = useRefresh();
  return useMutation({
    mutationFn: (widget: string) =>
      unwrap(
        client.DELETE('/api/v1/orgs/{org}/dashboards/{dashboard}/widgets/{widget}', {
          params: { path: { org, dashboard, widget } },
        }),
      ),
    onSuccess: () => void refresh(),
  });
}
