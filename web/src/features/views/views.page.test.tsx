import { fireEvent, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { beforeEach, describe, expect, it } from 'vitest';
import type { SavedView } from '../../api/types';
import { callsTo, joinServer, page } from '../../test/join';
import { renderApp } from '../../test/render';

// LAUN-253: the Views page, the view page and "Save as view".

const view = (over: Partial<SavedView> = {}): SavedView => ({
  id: '01a00000-0000-7000-8000-0000000000v1',
  name: 'Bugs I own',
  description: 'My open bugs',
  scope: 'personal',
  ownerId: 'u1',
  canEdit: true,
  config: {
    version: 1,
    filters: { state: ['Todo'], assignee: 'me' },
    layout: 'list',
    sort: 'updated',
    groupBy: 'state',
  },
  createdAt: '2026-11-01T00:00:00Z',
  updatedAt: '2026-11-01T00:00:00Z',
  ...over,
});

function server(items: SavedView[], routes = {}) {
  return joinServer({
    routes: {
      'GET /api/v1/orgs/:org/views': () => ({ json: { items } }),
      'GET /api/v1/orgs/:org/issues': () => ({ json: page([]) }),
      ...routes,
    },
  });
}

beforeEach(() => localStorage.clear());

describe('Views page', () => {
  it('shows the empty state with Create new view, and creates a personal view', async () => {
    const made = view();
    const api = server([], {
      'POST /api/v1/orgs/:org/views': () => ({ status: 201, json: made }),
      'GET /api/v1/orgs/:org/views/:view': () => ({ json: made }),
    });
    renderApp('/orbit/views');
    await screen.findByRole('heading', { name: 'Views' });
    await userEvent.click(screen.getByRole('button', { name: 'Create new view' }));
    const dlg = await screen.findByRole('dialog');
    await userEvent.type(within(dlg).getByRole('textbox', { name: 'Name' }), 'Bugs I own');
    expect(within(dlg).getByRole('combobox', { name: 'Save to' })).toHaveValue('personal');
    await userEvent.click(within(dlg).getByRole('button', { name: 'Create view' }));
    await screen.findByRole('heading', { name: 'Bugs I own' });
    const post = callsTo(api, 'POST', '/orgs/orbit/views');
    expect(post).toHaveLength(1);
    expect(post[0]!.body).toMatchObject({
      name: 'Bugs I own',
      scope: 'personal',
      config: { version: 1, filters: {} },
    });
  });

  it('lists personal and workspace views', async () => {
    server([
      view(),
      view({ id: 'w1', name: 'Team triage', scope: 'workspace', ownerId: 'u2', canEdit: false }),
    ]);
    renderApp('/orbit/views');
    const personal = await screen.findByRole('region', { name: 'Personal' });
    expect(within(personal).getByText('Bugs I own')).toBeInTheDocument();
    expect(
      within(await screen.findByRole('region', { name: 'Workspace' })).getByText('Team triage'),
    ).toBeInTheDocument();
  });
});

describe('View page', () => {
  it('re-runs the stored filters, offers Save changes after an edit, and renames', async () => {
    const v = view();
    const api = server([v], {
      'GET /api/v1/orgs/:org/views/:view': () => ({ json: v }),
      'PATCH /api/v1/orgs/:org/views/:view': () => ({ json: { ...v, name: 'Renamed' } }),
    });
    renderApp(`/orbit/views/${v.id}`);
    await screen.findByRole('heading', { name: 'Bugs I own' });
    await waitFor(() => expect(callsTo(api, 'GET', '/orgs/orbit/issues').length).toBeGreaterThan(0));
    const q = callsTo(api, 'GET', '/orgs/orbit/issues')[0]!.url.searchParams;
    expect(q.get('state')).toBe('Todo');
    expect(q.get('assignee')).toBe('me');
    expect(screen.queryByRole('button', { name: 'Save changes' })).not.toBeInTheDocument();
    // Rename from the menu.
    await userEvent.click(screen.getByRole('button', { name: 'View options' }));
    await userEvent.click(await screen.findByRole('menuitem', { name: 'Rename' }));
    const dlg = await screen.findByRole('dialog');
    const name = within(dlg).getByRole('textbox', { name: 'Name' });
    await userEvent.clear(name);
    await userEvent.type(name, 'Renamed');
    await userEvent.click(within(dlg).getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(callsTo(api, 'PATCH', `/views/${v.id}`)).toHaveLength(1));
    expect(callsTo(api, 'PATCH', `/views/${v.id}`)[0]!.body).toEqual({ name: 'Renamed' });
  });

  it('hides edit and delete from a reader of a workspace view', async () => {
    const v = view({ scope: 'workspace', ownerId: 'u2', canEdit: false });
    server([v], { 'GET /api/v1/orgs/:org/views/:view': () => ({ json: v }) });
    renderApp(`/orbit/views/${v.id}`);
    await screen.findByRole('heading', { name: 'Bugs I own' });
    await userEvent.click(screen.getByRole('button', { name: 'View options' }));
    expect(await screen.findByRole('menuitem', { name: 'Duplicate' })).toBeInTheDocument();
    expect(screen.queryByRole('menuitem', { name: 'Rename' })).not.toBeInTheDocument();
    expect(screen.queryByRole('menuitem', { name: /Delete/ })).not.toBeInTheDocument();
  });

  it('says not found for a view the server answers 404 to', async () => {
    server([], {
      'GET /api/v1/orgs/:org/views/:view': () => ({
        status: 404,
        json: { error: 'view not found', code: 'not_found' },
      }),
    });
    renderApp('/orbit/views/01a00000-0000-7000-8000-0000000000zz');
    await screen.findByText('View not found');
  });
});

describe('Delete', () => {
  it('goes back to the list with no "View not found" flash', async () => {
    const v = view();
    let deleted = false;
    const api = server([], {
      'GET /api/v1/orgs/:org/views': () => ({ json: { items: deleted ? [] : [v] } }),
      'GET /api/v1/orgs/:org/views/:view': () =>
        deleted ? { status: 404, json: { error: 'view not found', code: 'not_found' } } : { json: v },
      'DELETE /api/v1/orgs/:org/views/:view': () => {
        deleted = true;
        return { status: 204 };
      },
    });
    renderApp(`/orbit/views/${v.id}`);
    await screen.findByRole('heading', { name: 'Bugs I own' });
    await userEvent.click(screen.getByRole('button', { name: 'View options' }));
    await userEvent.click(await screen.findByRole('menuitem', { name: /Delete/ }));
    await userEvent.click(await screen.findByRole('button', { name: 'Delete view' }));
    await screen.findByRole('heading', { name: 'Views' });
    expect(screen.queryByText('View not found')).not.toBeInTheDocument();
    expect(callsTo(api, 'GET', `/views/${v.id}`)).toHaveLength(1);
  });
});

describe('Edit dialog', () => {
  it('sends the stored config when the scope changes, not the temporary filters', async () => {
    const v = view();
    const api = server([v], {
      'GET /api/v1/orgs/:org/views/:view': () => ({ json: v }),
      'PATCH /api/v1/orgs/:org/views/:view': () => ({ json: { ...v, scope: 'workspace' } }),
    });
    renderApp(`/orbit/views/${v.id}`);
    await screen.findByRole('heading', { name: 'Bugs I own' });
    await userEvent.type(await screen.findByRole('searchbox'), 'temp');
    await userEvent.click(screen.getByRole('button', { name: 'View options' }));
    await userEvent.click(await screen.findByRole('menuitem', { name: 'Edit…' }));
    const dlg = await screen.findByRole('dialog');
    await userEvent.selectOptions(within(dlg).getByRole('combobox', { name: 'Save to' }), 'workspace');
    await userEvent.click(within(dlg).getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(callsTo(api, 'PATCH', `/views/${v.id}`)).toHaveLength(1));
    const body = callsTo(api, 'PATCH', `/views/${v.id}`)[0]!.body as { config: { filters: object } };
    expect(JSON.stringify(body.config.filters)).not.toContain('temp');
    expect(body.config.filters).toEqual({ state: ['Todo'], assignee: 'me' });
  });
});

describe('Save as view', () => {
  it('opens from the filter bar and from Option+V, and sends the current filters', async () => {
    const made = view({ id: 'new1', name: 'Mine' });
    const api = server([], {
      'POST /api/v1/orgs/:org/views': () => ({ status: 201, json: made }),
      'GET /api/v1/orgs/:org/views/:view': () => ({ json: made }),
    });
    renderApp('/orbit/issues?state=Todo&view=board');
    await userEvent.click(await screen.findByRole('button', { name: 'Save as view' }));
    let dlg = await screen.findByRole('dialog');
    await userEvent.click(within(dlg).getByRole('button', { name: 'Cancel' }));
    fireEvent.keyDown(document.body, { key: '√', code: 'KeyV', altKey: true });
    dlg = await screen.findByRole('dialog');
    await userEvent.type(within(dlg).getByRole('textbox', { name: 'Name' }), 'Mine');
    await userEvent.selectOptions(within(dlg).getByRole('combobox', { name: 'Save to' }), 'workspace');
    await userEvent.click(within(dlg).getByRole('button', { name: 'Create view' }));
    await waitFor(() => expect(callsTo(api, 'POST', '/orgs/orbit/views')).toHaveLength(1));
    // A workspace view stores the filters only.
    expect(callsTo(api, 'POST', '/orgs/orbit/views')[0]!.body).toMatchObject({
      name: 'Mine',
      scope: 'workspace',
      config: { version: 1, filters: { state: ['Todo'] } },
    });
    expect(
      (callsTo(api, 'POST', '/orgs/orbit/views')[0]!.body as { config: object }).config,
    ).not.toHaveProperty('layout');
  });
});
