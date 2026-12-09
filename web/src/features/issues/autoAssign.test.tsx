import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it } from 'vitest';
import { DEFAULT_PREFS } from '../../lib/prefs';
import { baseRoutes, makeIssue, mockApi, states, team } from '../../test/mockApi';
import { renderApp } from '../../test/render';

// LAUN-297 (decisions-T65 #7): the two auto-assign switches, applied by the web app only.

const emptyRel = { blocks: [], blockedBy: [], related: [], duplicateOf: [], duplicates: [] };

function setup(prefs: object, assignee: { id: string; username: string; name: string } | null) {
  const issue = makeIssue(1, { assignee });
  return mockApi({
    ...baseRoutes([issue]),
    'GET /api/v1/me/preferences': () => ({ json: { ...DEFAULT_PREFS, ...prefs } }),
    'GET /api/v1/orgs/:org/teams': () => ({ json: { items: [team], nextCursor: null } }),
    'GET /api/v1/orgs/:org/teams/:team/states': () => ({ json: { items: states, nextCursor: null } }),
    'GET /api/v1/orgs/:org/issues/:issue': () => ({
      json: { ...issue, relations: emptyRel, stateHistory: [], attachments: [] },
    }),
    'GET /api/v1/orgs/:org/issues/:issue/comments': () => ({ json: { items: [], nextCursor: null } }),
    'PATCH /api/v1/orgs/:org/issues/:issue': () => ({ json: { ...issue, version: 2 } }),
  });
}
const patches = (api: { calls: { method: string; body?: unknown }[] }) =>
  api.calls.filter((c) => c.method === 'PATCH');

describe('assign me when I start an issue', () => {
  async function move(prefs: object, assignee: Parameters<typeof setup>[1], to: string) {
    const api = setup(prefs, assignee);
    const user = userEvent.setup();
    renderApp('/orbit/issue/ORB-1');
    await user.click(await screen.findByRole('button', { name: 'Status: Backlog' }));
    await user.click(await screen.findByRole('option', { name: to }));
    await waitFor(() => expect(patches(api)).toHaveLength(1));
    return patches(api)[0]!.body;
  }
  it('adds the person to the move of an unassigned issue to a started state', async () => {
    expect(await move({ autoAssignStart: true }, null, 'In Progress')).toMatchObject({
      state: 'In Progress',
      assignee: 'chen',
    });
  });
  it.each([
    ['the switch is off', {}, null, 'In Progress'],
    [
      'the issue has an assignee',
      { autoAssignStart: true },
      { id: 'u2', username: 'claude', name: 'Claude' },
      'In Progress',
    ],
    ['the state is not started', { autoAssignStart: true }, null, 'Todo'],
  ] as const)('does nothing when %s', async (_why, prefs, assignee, to) => {
    expect(await move(prefs, assignee, to)).not.toHaveProperty('assignee');
  });
});

describe('assign new issues to me', () => {
  beforeEach(() => {
    Object.defineProperty(HTMLElement.prototype, 'offsetParent', {
      configurable: true,
      get() {
        return (this as HTMLElement).parentNode;
      },
    });
  });
  afterEach(() => {
    delete (HTMLElement.prototype as { offsetParent?: unknown }).offsetParent;
  });
  async function open(prefs: object) {
    setup(prefs, null);
    const user = userEvent.setup();
    renderApp('/orbit/issues');
    await screen.findByText('Issue 1');
    await user.keyboard('c');
    const dialog = await screen.findByRole('dialog', { name: 'New issue' });
    await within(dialog).findByRole('button', { name: 'Status: Backlog' });
    return dialog;
  }
  it('starts the form with the person as the assignee', async () => {
    const dialog = await open({ autoAssignNew: true });
    await waitFor(() =>
      expect(within(dialog).getByRole('button', { name: /^Assignee: Chen/ })).toBeInTheDocument(),
    );
  });
  it('leaves the assignee empty when the switch is off', async () => {
    const dialog = await open({});
    expect(within(dialog).getByRole('button', { name: 'Assignee' })).toBeInTheDocument();
  });
});

describe('assign me when I start: a selection', () => {
  async function selectAndStart(boxes: string[]) {
    const i1 = makeIssue(1);
    const i2 = makeIssue(2);
    const api = mockApi({
      ...baseRoutes([i1, i2]),
      'GET /api/v1/me/preferences': () => ({ json: { ...DEFAULT_PREFS, autoAssignStart: true } }),
      'GET /api/v1/orgs/:org/teams': () => ({ json: { items: [team], nextCursor: null } }),
      'GET /api/v1/orgs/:org/teams/:team/states': () => ({ json: { items: states, nextCursor: null } }),
      'PATCH /api/v1/orgs/:org/issues/:issue': () => ({ json: { ...i1, version: 2 } }),
    });
    const user = userEvent.setup();
    renderApp('/orbit/issues');
    await screen.findByText('Issue 1');
    for (const b of boxes) await user.click(screen.getByRole('checkbox', { name: b }));
    await user.keyboard('s');
    const dialog = await screen.findByRole('dialog', { name: 'Change status' });
    await user.click(within(dialog).getByRole('option', { name: /In Progress/ }));
    await waitFor(() => expect(patches(api).length).toBeGreaterThanOrEqual(boxes.length));
    return patches(api).map((c) => c.body);
  }
  it('one selected issue gets the assignee', async () => {
    const bodies = await selectAndStart(['Select ORB-1']);
    expect(bodies[0]).toMatchObject({ state: 'In Progress', assignee: 'chen' });
  });
  it('several selected issues get none (like a group drop)', async () => {
    const bodies = await selectAndStart(['Select ORB-1', 'Select ORB-2']);
    expect(bodies).toHaveLength(2);
    for (const b of bodies) expect(b).not.toHaveProperty('assignee');
  });
});
