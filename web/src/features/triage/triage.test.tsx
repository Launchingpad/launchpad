import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it } from 'vitest';
import { baseRoutes, makeIssue, mockApi, team, states } from '../../test/mockApi';
import { renderApp } from '../../test/render';

// LAUN-281: the Triage inbox of one team.
const triageState = { id: 's0', name: 'Triage', type: 'triage', color: '#bec2c8' } as const;
const a = makeIssue(11, { title: 'Crash on login', state: triageState });
const b = makeIssue(12, { title: 'Typo in footer', state: triageState });

describe('triage page', () => {
  it('lists the queue with the snooze filter, and shows the badge in the sidebar', async () => {
    const urls: URL[] = [];
    mockApi({
      ...baseRoutes(),
      'GET /api/v1/orgs/:org/issues': (r) => {
        urls.push(r.url);
        return { json: { items: [a, b], nextCursor: null } };
      },
      'GET /api/v1/orgs/:org/triage/counts': () => ({
        json: { items: [{ teamId: team.id, count: 2, snoozed: 1 }] },
      }),
    });
    renderApp('/orbit/team/ORB/triage');
    expect(await screen.findByText('Crash on login')).toBeInTheDocument();
    const q = urls.find((u) => u.searchParams.get('stateType') === 'triage')!;
    expect(q.searchParams.get('team')).toBe('ORB');
    expect(q.searchParams.get('triageSnoozed')).toBe('hide');
    expect(await screen.findByRole('button', { name: 'Queue (2)' })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Snoozed (1)' })).toBeInTheDocument();
    expect(await screen.findByTestId('triage-badge-ORB')).toHaveTextContent('2');
    expect(screen.getByRole('link', { name: 'ORB Triage, 2 open' })).toHaveAttribute(
      'href',
      '/orbit/team/ORB/triage',
    );
  });

  it('accepts the current row with the key a, with a comment', async () => {
    let body: unknown;
    let issue = '';
    mockApi({
      ...baseRoutes(),
      'GET /api/v1/orgs/:org/issues': () => ({ json: { items: [a, b], nextCursor: null } }),
      'POST /api/v1/orgs/:org/issues/:issue/triage': (r) => {
        body = r.body;
        issue = r.params.issue!;
        return { json: { ...a, state: states[1] } };
      },
    });
    const user = userEvent.setup();
    renderApp('/orbit/team/ORB/triage');
    await screen.findByText('Crash on login');
    await user.keyboard('j'); // the second row
    await user.keyboard('a');
    const dialog = await screen.findByRole('dialog', { name: 'Accept ORB-12' });
    await user.type(within(dialog).getByLabelText('Comment (optional)'), 'looks real');
    await user.click(within(dialog).getByRole('button', { name: 'Accept' }));
    await waitFor(() => expect(issue).toBe('ORB-12'));
    expect(body).toEqual({ action: 'accept', comment: 'looks real' });
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument());
    expect(screen.getByRole('status')).toHaveTextContent('Accepted ORB-12. 1 left.');
    await waitFor(() => expect(document.activeElement?.tagName).toBe('LI')); // focus stays in the list
  });

  it('opens the current issue with Enter', async () => {
    mockApi({
      ...baseRoutes([a, b]),
      'GET /api/v1/orgs/:org/issues': () => ({ json: { items: [a, b], nextCursor: null } }),
    });
    const user = userEvent.setup();
    renderApp('/orbit/team/ORB/triage');
    await screen.findByText('Crash on login');
    await user.keyboard('j');
    await user.keyboard('{Enter}');
    expect(await screen.findByText('Description 12')).toBeInTheDocument();
  });

  it('declines with the button, and says so when the issue left Triage (409)', async () => {
    mockApi({
      ...baseRoutes(),
      'GET /api/v1/orgs/:org/issues': () => ({ json: { items: [a], nextCursor: null } }),
      'POST /api/v1/orgs/:org/issues/:issue/triage': () => ({
        status: 409,
        json: { error: 'the issue is not in Triage', code: 'conflict' },
      }),
    });
    const user = userEvent.setup();
    renderApp('/orbit/team/ORB/triage');
    await user.click(await screen.findByRole('button', { name: 'Decline ORB-11' }));
    const dialog = await screen.findByRole('dialog', { name: 'Decline ORB-11' });
    await user.click(within(dialog).getByRole('button', { name: 'Decline' }));
    expect(await screen.findByRole('alert')).toHaveTextContent('ORB-11: the issue is not in Triage');
  });

  it('marks a duplicate: the original must be chosen first', async () => {
    let body: unknown;
    const original = makeIssue(3, { title: 'Login crashes' });
    mockApi({
      ...baseRoutes(),
      'GET /api/v1/orgs/:org/issues': (r) =>
        r.url.searchParams.get('query')
          ? { json: { items: [original], nextCursor: null } }
          : { json: { items: [a], nextCursor: null } },
      'POST /api/v1/orgs/:org/issues/:issue/triage': (r) => {
        body = r.body;
        return { json: a };
      },
    });
    const user = userEvent.setup();
    renderApp('/orbit/team/ORB/triage');
    await screen.findByText('Crash on login');
    await user.keyboard('m');
    const dialog = await screen.findByRole('dialog', { name: 'Mark as duplicate ORB-11' });
    const submit = within(dialog).getByRole('button', { name: 'Mark as duplicate' });
    expect(submit).toBeDisabled();
    await user.click(within(dialog).getByRole('button', { name: /Original issue/ }));
    await user.type(await screen.findByPlaceholderText('Search by ID or title…'), 'login');
    await user.click(await screen.findByText('ORB-3 Login crashes'));
    expect(submit).toBeEnabled();
    await user.click(submit);
    await waitFor(() => expect(body).toEqual({ action: 'duplicate', duplicateOf: 'ORB-3' }));
  });

  it('snoozes until new activity, and until a time in the future', async () => {
    const bodies: unknown[] = [];
    mockApi({
      ...baseRoutes(),
      'GET /api/v1/orgs/:org/issues': () => ({ json: { items: [a], nextCursor: null } }),
      'PUT /api/v1/orgs/:org/issues/:issue/triage/snooze': (r) => {
        bodies.push(r.body);
        return { json: { snoozedAt: '2026-11-19T00:00:00Z', until: null, untilActivity: true } };
      },
    });
    const user = userEvent.setup();
    renderApp('/orbit/team/ORB/triage');
    await screen.findByText('Crash on login');
    await user.keyboard('s');
    await user.click(await screen.findByRole('button', { name: 'Until new activity' }));
    await waitFor(() => expect(bodies).toHaveLength(1));
    expect(bodies[0]).toEqual({ untilActivity: true });
    expect(screen.getByRole('status')).toHaveTextContent('Snoozed ORB-11. 0 left.');
    await user.click(screen.getByRole('button', { name: 'Snooze ORB-11' }));
    await user.click(await screen.findByRole('button', { name: 'Until tomorrow morning' }));
    await waitFor(() => expect(bodies).toHaveLength(2));
    const second = bodies[1] as { until: string; untilActivity: boolean };
    expect(Date.parse(second.until)).toBeGreaterThan(Date.now());
    expect(second.untilActivity).toBe(true); // whichever comes first
  });

  it('lists the snoozed issues and unsnoozes one', async () => {
    const urls: URL[] = [];
    let removed = '';
    mockApi({
      ...baseRoutes(),
      'GET /api/v1/orgs/:org/issues': (r) => {
        urls.push(r.url);
        return { json: { items: [a], nextCursor: null } };
      },
      'DELETE /api/v1/orgs/:org/issues/:issue/triage/snooze': (r) => {
        removed = r.params.issue!;
        return { status: 204 };
      },
    });
    const user = userEvent.setup();
    renderApp('/orbit/team/ORB/triage');
    await screen.findByText('Crash on login');
    await user.click(screen.getByRole('button', { name: 'Snoozed' }));
    await waitFor(() => expect(urls.some((u) => u.searchParams.get('triageSnoozed') === 'only')).toBe(true));
    await user.click(await screen.findByRole('button', { name: 'Unsnooze ORB-11' }));
    await waitFor(() => expect(removed).toBe('ORB-11'));
  });

  it('says so when the queue is empty or the team is unknown', async () => {
    mockApi({ ...baseRoutes() });
    renderApp('/orbit/team/ORB/triage');
    expect(await screen.findByText('Triage is empty')).toBeInTheDocument();
    mockApi({ ...baseRoutes() });
    renderApp('/orbit/team/ZZZ/triage');
    expect(await screen.findByText('Team not found')).toBeInTheDocument();
  });
});

describe('triage follow-ups (LAUN-377)', () => {
  const routes = (bodies: unknown[], reply: (n: number) => { status?: number; json: unknown }) => {
    let n = 0;
    mockApi({
      ...baseRoutes(),
      'GET /api/v1/orgs/:org/issues': (r) =>
        r.url.searchParams.get('query')
          ? { json: { items: [makeIssue(3, { title: 'Login crashes' })], nextCursor: null } }
          : { json: { items: [a, b], nextCursor: null } },
      'POST /api/v1/orgs/:org/issues/:issue/triage': (r) => {
        bodies.push(r.body);
        return reply(++n);
      },
    });
  };

  it('offers an undo with the issue in its name after a decision, and sends undo', async () => {
    const bodies: unknown[] = [];
    routes(bodies, () => ({ json: { ...a, state: states[1] } }));
    const user = userEvent.setup();
    renderApp('/orbit/team/ORB/triage');
    await screen.findByText('Crash on login');
    await user.keyboard('d');
    const dialog = await screen.findByRole('dialog', { name: 'Decline ORB-11' });
    expect(within(dialog).queryByLabelText('Comments')).toBeNull();
    await user.click(within(dialog).getByRole('button', { name: 'Decline' }));
    await user.click(await screen.findByRole('button', { name: 'Undo triage of ORB-11' }));
    await waitFor(() => expect(bodies).toHaveLength(2));
    expect(bodies[0]).toEqual({ action: 'decline' });
    expect(bodies[1]).toEqual({ action: 'undo' });
    await waitFor(() => expect(screen.queryByRole('button', { name: 'Undo triage of ORB-11' })).toBeNull());
  });

  it('opens the carry-over choices for a duplicate, says who can read the copy, and sends them', async () => {
    const bodies: unknown[] = [];
    routes(bodies, () => ({ json: { ...a, state: states[1] } }));
    const user = userEvent.setup();
    renderApp('/orbit/team/ORB/triage');
    await screen.findByText('Crash on login');
    await user.keyboard('m');
    const dialog = await screen.findByRole('dialog', { name: 'Mark as duplicate ORB-11' });
    expect(
      within(dialog).getByText(
        /Copying shows this issue's comments, files and links to everyone who can see the original/,
      ),
    ).toBeInTheDocument();
    await user.click(within(dialog).getByLabelText('Comments'));
    await user.click(within(dialog).getByLabelText('Followers'));
    await user.click(within(dialog).getByRole('button', { name: /Original issue/ }));
    await user.type(await screen.findByPlaceholderText('Search by ID or title…'), 'login');
    await user.click(await screen.findByText('ORB-3 Login crashes'));
    await user.click(within(dialog).getByRole('button', { name: 'Mark as duplicate' }));
    await waitFor(() => expect(bodies).toHaveLength(1));
    expect(bodies[0]).toEqual({
      action: 'duplicate',
      duplicateOf: 'ORB-3',
      carryOver: ['comments', 'followers'],
    });
    // The server refuses an undo after a carry-over: no button.
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    expect(screen.queryByRole('button', { name: /^Undo triage of/ })).toBeNull();
  });

  it('shows the server answer when an undo is refused', async () => {
    const bodies: unknown[] = [];
    routes(bodies, (n) =>
      n === 1
        ? { json: { ...a, state: states[1] } }
        : {
            status: 403,
            json: { error: 'only the person who triaged the issue can undo it', code: 'forbidden' },
          },
    );
    const user = userEvent.setup();
    renderApp('/orbit/team/ORB/triage');
    await screen.findByText('Crash on login');
    await user.keyboard('a');
    await user.click(await screen.findByRole('button', { name: 'Accept' }));
    await user.click(await screen.findByRole('button', { name: 'Undo triage of ORB-11' }));
    expect(await screen.findByRole('alert')).toHaveTextContent(
      'Only the person who triaged this issue can undo it.',
    );
  });
});
