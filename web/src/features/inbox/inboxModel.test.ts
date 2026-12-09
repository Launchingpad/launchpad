import { describe, expect, it } from 'vitest';
import type { InboxNotification } from '../../api/types';
import type { ViewOptions } from './inboxModel';
import {
  arrange,
  badgeText,
  DEFAULT_PREFS,
  parseFilter,
  parsePrefs,
  serverQuery,
  summary,
  target,
} from './inboxModel';

const n = (over: Partial<InboxNotification> = {}): InboxNotification => ({
  id: 'n1',
  kind: 'comment',
  createdAt: '2026-10-26T10:00:00Z',
  readAt: null,
  archivedAt: null,
  snoozedUntil: null,
  document: null,
  actor: { id: 'u2', username: 'ann', name: 'Ann' },
  issue: {
    id: 'i1',
    identifier: 'ORB-1',
    title: 'Fix it',
    teamKey: 'ORB',
    stateName: 'Todo',
    priority: 0,
    assignee: null,
  },
  project: null,
  data: {},
  ...over,
});

describe('summary', () => {
  it('says who did what for each kind', () => {
    expect(summary(n({ kind: 'assigned' }))).toBe('Ann assigned this to you');
    expect(summary(n({ kind: 'mention' }))).toBe('Ann mentioned you');
    expect(summary(n({ kind: 'comment' }))).toBe('Ann commented');
    expect(summary(n({ kind: 'new_issue' }))).toBe('Ann created this issue');
  });
  it('names both states of a move, and works with no actor', () => {
    const data = { fromStateName: 'Todo', toStateName: 'Done' };
    expect(summary(n({ kind: 'state_change', data }))).toBe('Ann moved this from Todo to Done');
    expect(summary(n({ kind: 'state_change', data, actor: null }))).toBe('Moved from Todo to Done');
    expect(summary(n({ kind: 'state_change', data: { toStateName: 'Done' }, actor: null }))).toBe(
      'Moved to Done',
    );
  });
  it('does not fail for a removed user', () => {
    expect(summary(n({ kind: 'mention', actor: null }))).toBe('Someone mentioned you');
  });
});

it('parses the filter from the address and defaults to unread', () => {
  expect(parseFilter('all')).toBe('all');
  expect(parseFilter('archived')).toBe('archived');
  expect(parseFilter('bogus')).toBe('unread');
  expect(parseFilter(null)).toBe('unread');
});

it('caps the badge', () => {
  expect(badgeText(7)).toBe('7');
  expect(badgeText(99)).toBe('99');
  expect(badgeText(100)).toBe('99+');
});

describe('project reminder rows (LAUN-196)', () => {
  const pn = n({
    kind: 'project_update_due',
    actor: null,
    issue: null,
    project: { id: 'p1', name: 'Launch' },
  });
  it('says an update is due and names the project', () => {
    expect(summary(pn)).toBe('A project update is due');
    expect(target(pn, 'orbit')).toEqual({ to: '/orbit/projects/p1', ident: 'Project', title: 'Launch' });
  });
  it('leads an issue row to the issue', () => {
    expect(target(n(), 'orbit')).toEqual({ to: '/orbit/issue/ORB-1', ident: 'ORB-1', title: 'Fix it' });
  });
});

describe('project follow rows (LAUN-277)', () => {
  const fn = (what: string, stateType?: 'completed' | 'canceled') =>
    n({
      kind: 'project_follow',
      project: { id: 'p1', name: 'Launch' },
      data: { what: what as never, stateType },
    });
  it('words the four things with fixed text', () => {
    expect(summary(fn('new_issue'))).toBe('Ann added an issue to Launch');
    expect(summary(fn('issue_closed', 'completed'))).toBe('Ann completed an issue in Launch');
    expect(summary(fn('issue_closed', 'canceled'))).toBe('Ann canceled an issue in Launch');
    expect(summary(fn('update'))).toBe('Ann posted an update on Launch');
    expect(summary(fn('description'))).toBe('Ann changed the description of Launch');
    expect(summary({ ...fn('update'), actor: null })).toBe('Someone posted an update on Launch');
  });
  it('leads to the issue when the row names one, else to the project', () => {
    expect(target(fn('new_issue'), 'orbit').to).toBe('/orbit/issue/ORB-1');
    expect(target({ ...fn('update'), issue: null }, 'orbit')).toEqual({
      to: '/orbit/projects/p1',
      ident: 'Project',
      title: 'Launch',
    });
  });
});

describe('pulse summary rows (LAUN-296)', () => {
  const pn = (data: object) =>
    n({ kind: 'pulse_summary', actor: null, issue: null, project: null, data: data as never });
  it('words the counts and the period, and leads to Pulse', () => {
    expect(summary(pn({ updates: 3, projects: 2, weekly: false }))).toBe(
      '3 project updates since the last summary from 2 projects',
    );
    expect(summary(pn({ updates: 1, projects: 1, weekly: true }))).toBe(
      '1 project update this week from 1 project',
    );
    expect(target(pn({ updates: 1, projects: 1, weekly: true }), 'orbit')).toEqual({
      to: '/orbit/pulse',
      ident: 'Pulse',
      title: 'Weekly summary',
    });
  });
});

describe('change request rows (LAUN-311)', () => {
  it.each([
    ['approved', 'A linked change request was approved'],
    ['changes_requested', 'Changes were requested on a linked change request'],
    ['merged', 'A linked change request was merged'],
    ['closed', 'A linked change request was closed'],
  ] as const)('says %s in a fixed sentence', (outcome, text) => {
    expect(summary(n({ kind: 'change_request', actor: null, data: { outcome } }))).toBe(text);
  });
});

describe('LAUN-294 arrange, search and prefs', () => {
  const rows = [
    n({ id: 'a', kind: 'comment', createdAt: '2026-10-26T12:00:00Z' }),
    n({ id: 'b', kind: 'mention', createdAt: '2026-10-26T11:00:00Z', readAt: '2026-10-26T11:30:00Z' }),
    n({
      id: 'c',
      kind: 'assigned',
      createdAt: '2026-10-25T10:00:00Z',
      issue: {
        id: 'i2',
        identifier: 'LAUN-2',
        title: 'Other',
        teamKey: 'LAUN',
        stateName: 'Done',
        priority: 0,
        assignee: null,
      },
    }),
  ];
  const base = {
    scope: 'all',
    priorityKinds: ['assigned', 'mention'],
    unreadFirst: false,
    groupBy: 'none',
    query: '',
  } satisfies ViewOptions;
  it('the Priority scope keeps only the chosen kinds', () => {
    expect(arrange(rows, { ...base, scope: 'priority' }).rows.map((r) => r.id)).toEqual(['b', 'c']);
    expect(arrange(rows, { ...base, scope: 'priority', priorityKinds: [] }).hidden).toBe(true);
  });
  it('unread first is stable: unread before read, newest first in each part', () => {
    expect(arrange(rows, { ...base, unreadFirst: true }).rows.map((r) => r.id)).toEqual(['a', 'c', 'b']);
  });
  it('groups by issue, type and day, in a fixed order', () => {
    expect(arrange(rows, { ...base, groupBy: 'issue' }).groups!.map((g) => g.rows.map((r) => r.id))).toEqual([
      ['a', 'b'],
      ['c'],
    ]);
    expect(arrange(rows, { ...base, groupBy: 'type' }).groups!.map((g) => g.label)).toEqual([
      'Assignment',
      'Mention',
      'Comment',
    ]);
    // Days are LOCAL days: 23:30 and 00:30 local are two groups, 10:00 and 10:05 are one, in any time zone.
    const at = (d: number, h: number, m: number) => new Date(2026, 9, d, h, m).toISOString();
    const days = [
      n({ id: 'x', createdAt: at(25, 23, 30) }),
      n({ id: 'y', createdAt: at(26, 0, 30) }),
      n({ id: 'z', createdAt: at(26, 10, 0) }),
    ];
    expect(arrange(days, { ...base, groupBy: 'day' }).groups!.map((g) => g.rows.map((r) => r.id))).toEqual([
      ['z', 'y'],
      ['x'],
    ]);
  });
  it('search matches title, identifier, type, team, state and actor; every word', () => {
    for (const q of ['other', 'laun-2', 'assignment', 'laun', 'done', 'ann', 'ann assign'])
      expect(arrange(rows, { ...base, query: q }).rows.map((r) => r.id)).toContain('c');
    expect(arrange(rows, { ...base, query: 'zzz' }).rows).toEqual([]);
  });
  it('prefs: a bad value falls back to the defaults', () => {
    expect(parsePrefs(null)).toEqual(DEFAULT_PREFS);
    expect(parsePrefs('{bad')).toEqual(DEFAULT_PREFS);
    expect(
      parsePrefs(JSON.stringify({ groupBy: 'x', badge: 'dot', priorityKinds: ['mention', 'nope'] })),
    ).toEqual({
      ...DEFAULT_PREFS,
      badge: 'dot',
      priorityKinds: ['mention'],
    });
  });
});

describe('serverQuery (LAUN-362)', () => {
  it('keeps 8 words, 200 bytes and no control character', () => {
    expect(serverQuery('  a  b\tc ')).toBe('a b c');
    expect(serverQuery('1 2 3 4 5 6 7 8 9 10')).toBe('1 2 3 4 5 6 7 8');
    expect(serverQuery('a\u0000b\u0007c')).toBe('a b c');
    const long = serverQuery('é'.repeat(300));
    expect(new TextEncoder().encode(long).length).toBeLessThanOrEqual(200);
    expect(long.length).toBeGreaterThan(50);
  });
});
