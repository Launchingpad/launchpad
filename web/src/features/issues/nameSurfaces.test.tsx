import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it } from 'vitest';
import type { InboxNotification } from '../../api/types';
import { summary } from '../inbox/inboxModel';
import { boardGroups } from '../../lib/group';
import { DEFAULT_PREFS } from '../../lib/prefs';
import { baseRoutes, makeComment, makeIssue, members, mockApi, projectOf, states } from '../../test/mockApi';
import { renderApp, renderAt } from '../../test/render';
import { PersonAvatar, PersonName } from '../../ui/PersonName';

// LAUN-297 (decisions-T65 #5): every person surface of the issue views follows the name display.

const emptyRel = { blocks: [], blockedBy: [], related: [], duplicateOf: [], duplicates: [] };
const prefs = (nameDisplay: string) => ({
  'GET /api/v1/me/preferences': () => ({ json: { ...DEFAULT_PREFS, nameDisplay } }),
});

describe('issue row', () => {
  it.each([
    ['username', 'chen'],
    ['full', 'Chen Li'],
  ])('title and screen reader text in %s mode', async (mode, shown) => {
    const issue = makeIssue(1, { assignee: { id: 'u1', username: 'chen', name: 'Chen Li' } });
    mockApi({ ...baseRoutes([issue]), ...prefs(mode) });
    renderApp('/orbit/issues');
    await screen.findByText('Issue 1');
    await waitFor(() => expect(document.querySelector(`[title="${shown}"]`)).not.toBeNull());
  });
  it('an empty name falls back to the username', async () => {
    const issue = makeIssue(1, { assignee: { id: 'u1', username: 'chen', name: '' } });
    mockApi({ ...baseRoutes([issue]), ...prefs('full') });
    renderApp('/orbit/issues');
    await screen.findByText('Issue 1');
    await waitFor(() => expect(document.querySelector('[title="chen"]')).not.toBeNull());
  });
});

describe('comments', () => {
  it('the reply button names the author as chosen, and Deleted user without one', async () => {
    const issue = makeIssue(1);
    mockApi({
      ...baseRoutes([issue]),
      ...prefs('username'),
      'GET /api/v1/orgs/:org/issues/:issue': () => ({
        json: { ...issue, relations: emptyRel, stateHistory: [], attachments: [] },
      }),
      'GET /api/v1/orgs/:org/issues/:issue/comments': () => ({
        json: {
          items: [makeComment('c1', { body: 'Root' }), makeComment('c2', { body: 'Gone', author: null })],
          nextCursor: null,
        },
      }),
    });
    renderApp('/orbit/issue/ORB-1');
    expect(await screen.findByRole('button', { name: 'Leave a reply to chen' })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Leave a reply to Deleted user' })).toBeInTheDocument();
  });
});

describe('inbox summary', () => {
  const n = (actor: { id: string; username: string; name: string } | null) =>
    ({ kind: 'comment', actor, data: {} }) as unknown as InboxNotification;
  it('names the actor as chosen', () => {
    const a = { id: 'u1', username: 'chen', name: 'Chen Li' };
    expect(summary(n(a))).toBe('Chen Li commented');
    expect(summary(n(a), 'username')).toBe('chen commented');
    expect(summary(n({ ...a, name: '' }), 'full')).toBe('chen commented');
    expect(summary(n(null), 'username')).toBe('Someone commented');
  });
});

describe('board group headings by assignee', () => {
  const members = [
    { username: 'zed', name: 'Amy Zed' },
    { username: 'abe', name: 'Zoe Abe' },
  ];
  const src = { states, members, labels: [], projects: [] };
  it('names and orders the columns by the chosen display', () => {
    const issue = makeIssue(1, { assignee: { id: 'u9', username: 'gone', name: 'Gone Away' } });
    const full = boardGroups('assignee', [issue], src, 'manual').map((g) => g.name);
    expect(full).toEqual(['Amy Zed', 'Zoe Abe', 'Gone Away', 'Unassigned']);
    const user = boardGroups('assignee', [issue], { ...src, nameDisplay: 'username' }, 'manual').map(
      (g) => g.name,
    );
    expect(user).toEqual(['abe', 'zed', 'gone', 'Unassigned']);
  });
});

describe('PersonName and PersonAvatar', () => {
  it('follow the display; the avatar initials come from the shown form', async () => {
    mockApi({ ...baseRoutes(), ...prefs('username') });
    const person = { name: 'Zoe Abe', username: 'abe' };
    const { container } = renderAt(
      <>
        <PersonName person={person} />
        <PersonAvatar person={person} />
        <PersonName person={{ name: '', username: '' }} fallback="Nobody" />
      </>,
    );
    await waitFor(() => expect(container.textContent).toContain('abe'));
    expect(container.textContent).toContain('A');
    expect(container.textContent).not.toContain('ZA');
    expect(container.textContent).toContain('Nobody');
  });
});

// LAUN-352: the surfaces LAUN-297 left: the reaction names, the linked author of a change request, the project
// lead pickers.
describe('reactions (LAUN-352)', () => {
  const groups = [
    {
      emoji: '👍',
      count: 2,
      users: [
        { id: 'u1', username: 'chen', name: 'Chen Li' },
        { id: 'u9', username: 'ada', name: '' },
      ],
    },
  ];
  it.each([
    ['username', 'chen, ada'],
    ['full', 'Chen Li, ada'],
  ])('the tooltip names who reacted in %s mode, an empty name falls back', async (mode, text) => {
    const issue = makeIssue(1, {});
    mockApi({
      ...baseRoutes([issue]),
      ...prefs(mode),
      'GET /api/v1/orgs/:org/issues/:issue': () => ({
        json: { ...issue, reactions: groups, relations: emptyRel, stateHistory: [], attachments: [] },
      }),
    });
    renderApp('/orbit/issue/ORB-1');
    const bar = await screen.findByRole('group', { name: 'Issue reactions' });
    await waitFor(() =>
      expect(within(bar).getByRole('button', { name: /👍 2/ })).toHaveAttribute('title', text),
    );
  });
});

describe('change request author (LAUN-352)', () => {
  it.each([
    ['username', 'chen'],
    ['full', 'Chen Li'],
  ])('shows the linked member in %s mode', async (mode, shown) => {
    const issue = makeIssue(1);
    mockApi({
      ...baseRoutes([issue]),
      ...prefs(mode),
      'GET /api/v1/orgs/:org/issues/:issue': () => ({
        json: {
          ...issue,
          relations: emptyRel,
          stateHistory: [],
          attachments: [],
          changeRequests: [
            {
              id: 'cr1',
              integrationId: 'int-1',
              provider: 'gitlab',
              repoPath: 'example-org/app',
              number: 5,
              url: 'https://gitlab.example.com/example-org/app/-/merge_requests/5',
              title: 'A change',
              author: 'host-login',
              authorUser: { id: 'u1', username: 'chen', name: 'Chen Li' },
              state: 'open',
              changesRequested: false,
              checks: null,
              createdAt: '2026-10-02T00:00:00Z',
              updatedAt: '2026-10-02T00:00:00Z',
            },
          ],
        },
      }),
    });
    renderApp('/orbit/issue/ORB-1');
    await screen.findByText(/linked, not verified/);
    await waitFor(() =>
      expect(
        screen.getByText(
          (_c, el) => el?.tagName === 'SPAN' && el.textContent?.endsWith(`by ${shown}`) === true,
        ),
      ).toBeInTheDocument(),
    );
  });
});

const project = projectOf({
  id: '01a00000-0000-7000-8000-000000000001',
  name: 'Alpha',
  description: '',
  content: '',
  contentTruncated: false,
  state: 'started' as const,
  lead: null,
  startDate: null,
  targetDate: null,
  teams: [{ id: 'team1', key: 'ORB', name: 'Orbit' }],
  labels: [],
  version: 3,
  createdAt: '2026-10-01T00:00:00Z',
  updatedAt: '2026-10-01T00:00:00Z',
  startedAt: null,
  completedAt: null,
  canceledAt: null,
  archivedAt: null,
  avatarUrl: null,
  emoji: null,
  issueCounts: { total: 0, scope: 0, done: 0, started: 0, canceled: 0 },
});

describe('project lead pickers (LAUN-352)', () => {
  const route = (mode: string, name?: string) => ({
    ...baseRoutes(),
    ...prefs(mode),
    'GET /api/v1/orgs/:org/projects': () => ({ json: { items: [project], nextCursor: null } }),
    'GET /api/v1/orgs/:org/milestones': () => ({ json: { items: [], nextCursor: null } }),
    ...(name === undefined
      ? {}
      : {
          'GET /api/v1/orgs/:org/users': () => ({
            json: {
              items: members.map((m) => (m.username === 'chen' ? { ...m, name } : m)),
              nextCursor: null,
            },
          }),
        }),
  });
  it.each([
    ['username', undefined, 'chen', 'Chen'],
    ['full', undefined, 'Chen', 'chen'],
    ['full', '', 'chen', ''],
  ])('dialog in %s mode, name %j: option "%s", hint "%s", then the chip', async (mode, name, shown, hint) => {
    mockApi(route(mode, name));
    renderApp('/orbit/projects');
    await userEvent.click(await screen.findByRole('button', { name: 'New project' }));
    const dlg = await screen.findByRole('dialog');
    await userEvent.click(within(dlg).getByRole('button', { name: /^Lead/ }));
    const opt = await within(dlg).findByRole('option', { name: new RegExp(`^${shown}`) });
    expect(opt.textContent).toContain(shown);
    if (hint) expect(opt.textContent).toContain(hint);
    await userEvent.click(opt);
    expect(within(dlg).getByRole('button', { name: new RegExp(`^Lead.*${shown}`) })).toBeInTheDocument();
  });
  it.each([
    ['username', undefined, 'chen', 'Chen'],
    ['full', undefined, 'Chen', 'chen'],
    ['full', '', 'chen', ''],
  ])('filter bar in %s mode, name %j: label "%s", hint "%s"', async (mode, name, shown, hint) => {
    mockApi(route(mode, name));
    renderApp('/orbit/projects');
    await userEvent.click(
      await within(await screen.findByRole('toolbar', { name: 'Filters' })).findByRole('button', {
        name: /^Lead/,
      }),
    );
    const opt = await screen.findByRole('option', { name: new RegExp(`^${shown}`) });
    expect(opt.textContent).toContain(shown);
    if (hint) expect(opt.textContent).toContain(hint);
  });
});
