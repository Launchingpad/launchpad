import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it } from 'vitest';
import type { Customer, CustomerRequest } from '../../api/types';
import { callsTo, joinServer, page } from '../../test/join';
import { baseRoutes, makeIssue, mockApi, team, type Handler } from '../../test/mockApi';
import { renderApp } from '../../test/render';

// LAUN-287: the Customers page, the customer page and the Customers block.

const C1 = '01a00000-0000-7000-8000-0000000000c1';
const C2 = '01a00000-0000-7000-8000-0000000000c2';

const customer = (id: string, name: string, over: Partial<Customer> = {}): Customer => ({
  id,
  name,
  domains: ['acme.example.com'],
  owner: null,
  status: 'active',
  tier: 'Gold',
  size: null,
  revenue: 1200,
  notes: '',
  requestCount: 1,
  createdAt: '2026-11-01T00:00:00Z',
  updatedAt: '2026-11-01T00:00:00Z',
  ...over,
});

const request = (over: Partial<CustomerRequest> = {}): CustomerRequest => ({
  id: '01a00000-0000-7000-8000-0000000000r1',
  customerId: C1,
  customerName: 'Acme',
  customerTier: 'Gold',
  body: 'Please add <b>export</b>',
  sourceUrl: 'https://support.example.com/t/1',
  requesterName: 'Ann',
  requesterEmail: 'ann@example.com',
  important: true,
  requestedAt: '2026-11-02T10:00:00Z',
  issue: { id: 'i1', identifier: 'ORB-7', title: 'Export', stateName: 'In Progress', stateType: 'started' },
  project: null,
  createdBy: null,
  createdAt: '2026-11-02T10:00:00Z',
  updatedAt: '2026-11-02T10:00:00Z',
  ...over,
});

describe('Customers page', () => {
  it('lists customers with their request counts and opens one', async () => {
    joinServer({
      routes: {
        'GET /api/v1/orgs/:org/customers': () => ({
          json: page([customer(C1, 'Acme'), customer(C2, 'Beta', { requestCount: 3, tier: '' })]),
        }),
        'GET /api/v1/orgs/:org/customers/:customer': () => ({ json: customer(C1, 'Acme') }),
        'GET /api/v1/orgs/:org/customers/:customer/requests': () => ({ json: page([request()]) }),
      },
    });
    renderApp('/orbit/customers');
    const list = await screen.findByRole('list', { name: 'Customers' });
    expect(within(list).getByText('Acme')).toBeInTheDocument();
    expect(within(list).getByText('3 requests')).toBeInTheDocument();
    await userEvent.click(within(list).getByText('Acme'));
    await screen.findByRole('heading', { name: 'Acme' });
    const reqs = await screen.findByRole('list', { name: 'Customer requests' });
    // The request is plain text: the markup in it is not rendered.
    expect(within(reqs).getByText('Please add <b>export</b>')).toBeInTheDocument();
    expect(within(reqs).getByText(/ORB-7 Export \(In Progress\)/)).toBeInTheDocument();
  });

  it('loads more customers with the cursor', async () => {
    const api = joinServer({
      routes: {
        'GET /api/v1/orgs/:org/customers': (req) =>
          req.url.searchParams.get('cursor') === 'next1'
            ? { json: { items: [customer(C2, 'Beta')], nextCursor: null } }
            : { json: { items: [customer(C1, 'Acme')], nextCursor: 'next1' } },
      },
    });
    renderApp('/orbit/customers');
    await screen.findByText('Acme');
    expect(callsTo(api, 'GET', '/orgs/orbit/customers')[0]!.url.searchParams.get('limit')).toBe('100');
    await userEvent.click(screen.getByRole('button', { name: 'Load more' }));
    await screen.findByText('Beta');
    expect(screen.getByText('Acme')).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Load more' })).not.toBeInTheDocument();
  });

  it('adds a customer', async () => {
    const api = joinServer({
      routes: {
        'GET /api/v1/orgs/:org/customers': () => ({ json: page([]) }),
        'POST /api/v1/orgs/:org/customers': () => ({
          status: 201,
          json: customer(C1, 'Acme', { requestCount: 0 }),
        }),
        'GET /api/v1/orgs/:org/customers/:customer': () => ({
          json: customer(C1, 'Acme', { requestCount: 0 }),
        }),
        'GET /api/v1/orgs/:org/customers/:customer/requests': () => ({ json: page([]) }),
      },
    });
    renderApp('/orbit/customers');
    await screen.findByText('No customers');
    await userEvent.click(screen.getByRole('button', { name: 'Add customer' }));
    const dlg = await screen.findByRole('dialog');
    await userEvent.type(within(dlg).getByRole('textbox', { name: 'Name' }), 'Acme');
    await userEvent.type(within(dlg).getByRole('textbox', { name: 'Domains' }), 'acme.example.com, acme.io');
    await userEvent.type(within(dlg).getByRole('textbox', { name: /Revenue/ }), '1200');
    await userEvent.click(within(dlg).getByRole('button', { name: 'Add customer' }));
    await screen.findByRole('heading', { name: 'Acme' });
    const post = callsTo(api, 'POST', '/orgs/orbit/customers');
    expect(post).toHaveLength(1);
    expect(post[0]!.body).toMatchObject({
      name: 'Acme',
      domains: ['acme.example.com', 'acme.io'],
      status: 'active',
      revenue: 1200,
    });
  });

  it('refuses a revenue that is not a number', async () => {
    const api = joinServer({
      routes: { 'GET /api/v1/orgs/:org/customers': () => ({ json: page([]) }) },
    });
    renderApp('/orbit/customers');
    await screen.findByText('No customers');
    await userEvent.click(screen.getByRole('button', { name: 'Add customer' }));
    const dlg = await screen.findByRole('dialog');
    await userEvent.type(within(dlg).getByRole('textbox', { name: 'Name' }), 'Acme');
    await userEvent.type(within(dlg).getByRole('textbox', { name: /Revenue/ }), '12x');
    await userEvent.click(within(dlg).getByRole('button', { name: 'Add customer' }));
    expect(await within(dlg).findByRole('alert')).toHaveTextContent('Revenue must be a whole number');
    expect(callsTo(api, 'POST', '/orgs/orbit/customers')).toHaveLength(0);
  });
});

describe('Customer page (admin)', () => {
  it('shows merge, delete and the export to an admin, and merges a duplicate', async () => {
    const api = joinServer({
      routes: {
        'GET /api/v1/orgs/:org/customers': () => ({
          json: page([customer(C1, 'Acme'), customer(C2, 'Acme Inc')]),
        }),
        'GET /api/v1/orgs/:org/customers/:customer': () => ({ json: customer(C1, 'Acme') }),
        'GET /api/v1/orgs/:org/customers/:customer/requests': () => ({ json: page([]) }),
        'POST /api/v1/orgs/:org/customers/:customer/merge': () => ({ json: customer(C1, 'Acme') }),
      },
    });
    renderApp(`/orbit/customers/${C1}`);
    await screen.findByRole('heading', { name: 'Acme' });
    expect(screen.getByRole('link', { name: /Export all requests/ })).toBeInTheDocument();
    await userEvent.click(screen.getByRole('button', { name: 'Merge a duplicate' }));
    const dlg = await screen.findByRole('dialog');
    await userEvent.selectOptions(within(dlg).getByRole('combobox', { name: 'Duplicate customer' }), C2);
    await userEvent.click(within(dlg).getByRole('button', { name: /Merge and delete/ }));
    await waitFor(() => expect(callsTo(api, 'POST', `/orgs/orbit/customers/${C1}/merge`)).toHaveLength(1));
    expect(callsTo(api, 'POST', `/orgs/orbit/customers/${C1}/merge`)[0]!.body).toEqual({ sourceId: C2 });
  });
});

describe('Requests on the customer page', () => {
  const routes = (extra: Record<string, () => { status?: number; json?: unknown }> = {}) => ({
    'GET /api/v1/orgs/:org/customers': () => ({ json: page([customer(C1, 'Acme')]) }),
    'GET /api/v1/orgs/:org/customers/:customer': () => ({ json: customer(C1, 'Acme') }),
    'GET /api/v1/orgs/:org/customers/:customer/requests': () => ({ json: page([request()]) }),
    ...extra,
  });

  it('groups the revenue digits', async () => {
    joinServer({ routes: routes() });
    renderApp(`/orbit/customers/${C1}`);
    await screen.findByRole('heading', { name: 'Acme' });
    expect(screen.getByText('1,200')).toBeInTheDocument();
  });

  it('asks before it deletes a request, and names the requester on the buttons', async () => {
    const api = joinServer({
      routes: routes({ 'DELETE /api/v1/orgs/:org/customer-requests/:request': () => ({ status: 204 }) }),
    });
    renderApp(`/orbit/customers/${C1}`);
    expect(
      await screen.findByRole('button', { name: 'Clear important on request from Ann' }),
    ).toBeInTheDocument();
    await userEvent.click(screen.getByRole('button', { name: 'Delete request from Ann' }));
    expect(callsTo(api, 'DELETE', '/orgs/orbit/customer-requests/' + request().id)).toHaveLength(0);
    const dlg = await screen.findByRole('dialog');
    await userEvent.click(within(dlg).getByRole('button', { name: 'Cancel' }));
    expect(callsTo(api, 'DELETE', '/orgs/orbit/customer-requests/' + request().id)).toHaveLength(0);
    await userEvent.click(screen.getByRole('button', { name: 'Delete request from Ann' }));
    await userEvent.click(
      within(await screen.findByRole('dialog')).getByRole('button', { name: 'Delete request' }),
    );
    await waitFor(() =>
      expect(callsTo(api, 'DELETE', '/orgs/orbit/customer-requests/' + request().id)).toHaveLength(1),
    );
  });

  it('shows the error when a request cannot be changed', async () => {
    joinServer({
      routes: routes({
        'PATCH /api/v1/orgs/:org/customer-requests/:request': () => ({
          status: 403,
          json: { error: 'only an org admin can detach a request', code: 'forbidden' },
        }),
      }),
    });
    renderApp(`/orbit/customers/${C1}`);
    await userEvent.click(await screen.findByRole('button', { name: 'Clear important on request from Ann' }));
    expect(await screen.findByRole('alert')).toHaveTextContent('only an org admin can detach a request');
  });
});

describe('Customers block on an issue', () => {
  const emptyRel = { blocks: [], blockedBy: [], related: [], duplicateOf: [], duplicates: [] };
  const issueRoutes = (extra: Record<string, Handler>) => {
    const issue = makeIssue(1, {});
    return {
      ...baseRoutes(),
      'GET /api/v1/orgs/:org/teams': () => ({ json: { items: [team], nextCursor: null } }),
      'GET /api/v1/orgs/:org/issues': () => ({ json: { items: [], nextCursor: null } }),
      'GET /api/v1/orgs/:org/issues/:issue': () => ({
        json: { ...issue, relations: emptyRel, stateHistory: [], attachments: [] },
      }),
      'GET /api/v1/orgs/:org/issues/:issue/comments': () => ({ json: { items: [], nextCursor: null } }),
      'GET /api/v1/orgs/:org/projects': () => ({ json: { items: [], nextCursor: null } }),
      'GET /api/v1/orgs/:org/issues/:issue/subscription': () => ({ json: { state: 'default', reasons: [] } }),
      ...extra,
    };
  };

  it('lists the requests with a count', async () => {
    mockApi(
      issueRoutes({
        'GET /api/v1/orgs/:org/issues/:issue/customer-requests': () => ({ json: page([request()]) }),
      }),
    );
    renderApp('/orbit/issue/ORB-1');
    const block = await screen.findByRole('region', { name: 'Customers (1)' });
    expect(within(block).getByText('Please add <b>export</b>')).toBeInTheDocument();
    expect(within(block).getByRole('link', { name: 'Acme' })).toHaveAttribute(
      'href',
      `/orbit/customers/${C1}`,
    );
  });

  it('loads more requests with the cursor', async () => {
    mockApi(
      issueRoutes({
        'GET /api/v1/orgs/:org/issues/:issue/customer-requests': (req) =>
          req.url.searchParams.get('cursor') === 'r2'
            ? { json: { items: [request({ id: 'r-2', body: 'Second ask' })], nextCursor: null } }
            : { json: { items: [request()], nextCursor: 'r2' } },
      }),
    );
    renderApp('/orbit/issue/ORB-1');
    const block = await screen.findByRole('region', { name: 'Customers (1+)' });
    await userEvent.click(within(block).getByRole('button', { name: 'Load more' }));
    await within(block).findByText('Second ask');
    expect(within(block).getByText('Please add <b>export</b>')).toBeInTheDocument();
    expect(within(block).queryByRole('button', { name: 'Load more' })).not.toBeInTheDocument();
  });

  it('shows a quiet line, not an alert, when the block cannot load', async () => {
    mockApi(issueRoutes({}));
    renderApp('/orbit/issue/ORB-1');
    const block = await screen.findByRole('region', { name: 'Customers' });
    await within(block).findByText(/Could not load customer requests/);
    expect(screen.queryByRole('alert')).toBeNull();
  });
});
