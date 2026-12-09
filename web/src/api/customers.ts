import {
  useInfiniteQuery,
  useMutation,
  useQuery,
  useQueryClient,
  type QueryClient,
} from '@tanstack/react-query';
import { client, unwrap } from './client';
import { keys } from './keys';
import { useOrgSlug } from './org';
import { uuid } from '../lib/uuid';
import type {
  CustomerInput,
  CustomerRequestInput,
  UpdateCustomerInput,
  UpdateCustomerRequestInput,
} from './types';

// LAUN-287 (decisions-T110): customers and customer requests.

export interface CustomerFilters {
  q?: string;
  status?: 'prospect' | 'active' | 'churned';
  tier?: string;
  /** Page size (LAUN-394): the page asks for a small one and shows "Load more"; a picker takes the server default. */
  limit?: number;
}

/** LAUN-394: the page size of the lists with a "Load more" button. */
export const LIST_PAGE = 100;

/** The customers by name, each with the count of the requests the caller can see. */
export function useCustomers(filters: CustomerFilters = {}) {
  const org = useOrgSlug();
  return useInfiniteQuery({
    queryKey: [...keys.customers(org), 'list', filters] as const,
    initialPageParam: undefined as string | undefined,
    queryFn: ({ pageParam }) =>
      unwrap(
        client.GET('/api/v1/orgs/{org}/customers', {
          params: {
            path: { org },
            query: {
              ...(filters.q ? { q: filters.q } : {}),
              ...(filters.status ? { status: filters.status } : {}),
              ...(filters.tier ? { tier: filters.tier } : {}),
              ...(filters.limit ? { limit: filters.limit } : {}),
              ...(pageParam ? { cursor: pageParam } : {}),
            },
          },
        }),
      ),
    getNextPageParam: (last) => last.nextCursor ?? undefined,
    select: (d) => d.pages.flatMap((p) => p.items),
  });
}

export function useCustomer(id: string | undefined) {
  const org = useOrgSlug();
  return useQuery({
    queryKey: [...keys.customers(org), 'one', id] as const,
    enabled: !!id,
    queryFn: () =>
      unwrap(
        client.GET('/api/v1/orgs/{org}/customers/{customer}', { params: { path: { org, customer: id! } } }),
      ),
  });
}

/** What a request list is about: a customer, an issue (its key) or a project (its id). */
export type RequestScope =
  { kind: 'customer'; id: string } | { kind: 'issue'; identifier: string } | { kind: 'project'; id: string };

export function useCustomerRequests(scope: RequestScope, limit?: number) {
  const org = useOrgSlug();
  const id = scope.kind === 'issue' ? scope.identifier : scope.id;
  return useInfiniteQuery({
    queryKey: [...keys.customerRequests(org), scope.kind, id, limit ?? 0] as const,
    initialPageParam: undefined as string | undefined,
    queryFn: ({ pageParam }) => {
      const query = { ...(limit ? { limit } : {}), ...(pageParam ? { cursor: pageParam } : {}) };
      switch (scope.kind) {
        case 'customer':
          return unwrap(
            client.GET('/api/v1/orgs/{org}/customers/{customer}/requests', {
              params: { path: { org, customer: scope.id }, query },
            }),
          );
        case 'issue':
          return unwrap(
            client.GET('/api/v1/orgs/{org}/issues/{issue}/customer-requests', {
              params: { path: { org, issue: scope.identifier }, query },
            }),
          );
        case 'project':
          return unwrap(
            client.GET('/api/v1/orgs/{org}/projects/{project}/customer-requests', {
              params: { path: { org, project: scope.id }, query },
            }),
          );
      }
    },
    getNextPageParam: (last) => last.nextCursor ?? undefined,
    select: (d) => d.pages.flatMap((p) => p.items),
  });
}

/** Also on error: the page must show what the server holds. */
function refresh(qc: QueryClient, org: string): Promise<unknown> {
  void qc.invalidateQueries({ queryKey: keys.customerRequests(org) });
  return qc.invalidateQueries({ queryKey: keys.customers(org) });
}

export function useCreateCustomer() {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    mutationFn: (body: CustomerInput) =>
      unwrap(
        client.POST('/api/v1/orgs/{org}/customers', {
          params: { path: { org }, header: { 'Idempotency-Key': uuid() } },
          body,
        }),
      ),
    onSettled: () => refresh(qc, org),
  });
}

export function useUpdateCustomer() {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    mutationFn: ({ id, body }: { id: string; body: UpdateCustomerInput }) =>
      unwrap(
        client.PATCH('/api/v1/orgs/{org}/customers/{customer}', {
          params: { path: { org, customer: id } },
          body,
        }),
      ),
    onSettled: () => refresh(qc, org),
  });
}

export function useDeleteCustomer() {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    mutationFn: (id: string) =>
      unwrap(
        client.DELETE('/api/v1/orgs/{org}/customers/{customer}', { params: { path: { org, customer: id } } }),
      ),
    onSettled: () => refresh(qc, org),
  });
}

/** Merge `sourceId` into `id`: the source is deleted and its requests move. */
export function useMergeCustomers() {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    mutationFn: ({ id, sourceId }: { id: string; sourceId: string }) =>
      unwrap(
        client.POST('/api/v1/orgs/{org}/customers/{customer}/merge', {
          params: { path: { org, customer: id }, header: { 'Idempotency-Key': uuid() } },
          body: { sourceId },
        }),
      ),
    onSettled: () => refresh(qc, org),
  });
}

export function useCreateCustomerRequest() {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    mutationFn: ({ customerId, body }: { customerId: string; body: CustomerRequestInput }) =>
      unwrap(
        client.POST('/api/v1/orgs/{org}/customers/{customer}/requests', {
          params: { path: { org, customer: customerId }, header: { 'Idempotency-Key': uuid() } },
          body,
        }),
      ),
    onSettled: () => refresh(qc, org),
  });
}

export function useUpdateCustomerRequest() {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    mutationFn: ({ id, body }: { id: string; body: UpdateCustomerRequestInput }) =>
      unwrap(
        client.PATCH('/api/v1/orgs/{org}/customer-requests/{request}', {
          params: { path: { org, request: id } },
          body,
        }),
      ),
    onSettled: () => refresh(qc, org),
  });
}

export function useDeleteCustomerRequest() {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    mutationFn: (id: string) =>
      unwrap(
        client.DELETE('/api/v1/orgs/{org}/customer-requests/{request}', {
          params: { path: { org, request: id } },
        }),
      ),
    onSettled: () => refresh(qc, org),
  });
}

/** The admin CSV export. The browser downloads it with the session cookie, so the link is the route. */
export function customerRequestsExportPath(apiBase: string, org: string): string {
  return `${apiBase}/api/v1/orgs/${encodeURIComponent(org)}/customer-requests/export`;
}
