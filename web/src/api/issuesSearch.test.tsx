import { renderHook, waitFor } from '@testing-library/react';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import type { ReactNode } from 'react';
import { describe, expect, it } from 'vitest';
import { OrgProvider } from './org';
import { useIssuesInfinite } from './queries';
import { emptyFilters } from '../features/issues/filters';
import type { FilterNode } from '../features/issues/advancedFilter';
import { mockApi } from '../test/mockApi';

const wrapper = ({ children }: { children: ReactNode }) => (
  <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
    <OrgProvider slug="orbit">{children}</OrgProvider>
  </QueryClientProvider>
);

// LAUN-288: a long filter goes in a POST body (a long URL is refused by the proxy); the flat filters go with it.
describe('issue list with an advanced filter', () => {
  it('uses GET for a short filter', async () => {
    const m = mockApi({
      'GET /api/v1/orgs/:org/issues': () => ({ json: { items: [], nextCursor: null } }),
    });
    const adv: FilterNode = { field: 'blocked', op: 'is', value: true };
    renderHook(() => useIssuesInfinite({ ...emptyFilters, adv }), { wrapper });
    await waitFor(() => expect(m.calls).toHaveLength(1));
    expect(m.calls[0]?.method).toBe('GET');
    expect(m.calls[0]?.url.searchParams.get('filter')).toBe(JSON.stringify(adv));
  });
  it('uses POST /issues/search for a long filter and keeps the flat filters as rules', async () => {
    document.cookie = 'odt_csrf=csrf-test; path=/';
    const m = mockApi({
      'POST /api/v1/orgs/:org/issues/search': () => ({ json: { items: [], nextCursor: null } }),
    });
    const adv: FilterNode = {
      field: 'assignee',
      op: 'in',
      value: Array.from({ length: 100 }, (_, i) => `person-number-${i}-with-a-long-name`),
    };
    renderHook(() => useIssuesInfinite({ ...emptyFilters, state: ['Todo'], adv }), { wrapper });
    await waitFor(() => expect(m.calls).toHaveLength(1));
    expect(m.calls[0]?.method).toBe('POST');
    expect(m.calls[0]?.body).toMatchObject({
      filter: { and: [adv, { field: 'state', op: 'in', value: ['Todo'] }] },
      orderBy: 'updatedAt',
    });
  });
});
