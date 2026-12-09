import { describe, expect, it } from 'vitest';
import { projectOf } from '../../test/mockApi';
import type { Project } from '../../api/types';
import { defaultView, parseView } from './projectsView';
import {
  barOf,
  cycleBands,
  datePatch,
  daysBetween,
  edgesFromReads,
  groupRows,
  isViolated,
  moveDates,
  rangeOf,
  ticksOf,
  widthOf,
  xOf,
} from './timeline';

const P = (name: string, over: Partial<Project> = {}) =>
  projectOf({
    id: name,
    name,
    state: 'started',
    lead: null,
    targetDate: null,
    startDate: null,
    teams: [],
    ...over,
  }) as unknown as Project;
const TODAY = '2026-11-10';

describe('barOf', () => {
  it('draws both dates, one date, or nothing', () => {
    expect(barOf({ startDate: '2026-11-01', targetDate: '2026-11-20' })).toEqual({
      start: '2026-11-01',
      end: '2026-11-20',
      hasStart: true,
      hasTarget: true,
    });
    expect(barOf({ startDate: null, targetDate: '2026-11-20' })).toMatchObject({
      start: '2026-11-20',
      end: '2026-11-20',
      hasStart: false,
    });
    expect(barOf({ startDate: '2026-11-02', targetDate: null })).toMatchObject({
      start: '2026-11-02',
      end: '2026-11-02',
      hasTarget: false,
    });
    expect(barOf({ startDate: null, targetDate: null })).toBeNull();
  });
  it('uses the override dates', () => {
    expect(
      barOf({ startDate: null, targetDate: null }, { startDate: '2026-11-01', targetDate: '2026-11-03' }),
    ).not.toBeNull();
  });
});

describe('range and axis', () => {
  it('always holds today and snaps the start to a Monday in day and week zoom', () => {
    const r = rangeOf([], TODAY, 'week');
    expect(new Date(`${r.from}T00:00:00Z`).getUTCDay()).toBe(1);
    expect(r.from <= TODAY && TODAY <= r.to).toBe(true);
    expect(r.days).toBe(daysBetween(r.from, r.to) + 1);
  });
  it('snaps to the first day of the week the person chose (LAUN-403)', () => {
    for (const first of [0, 1, 6]) {
      const r = rangeOf([], TODAY, 'week', first);
      expect(new Date(`${r.from}T00:00:00Z`).getUTCDay()).toBe(first);
      expect(
        ticksOf(r, 'week', first).every((t) => new Date(`${t.day}T00:00:00Z`).getUTCDay() === first),
      ).toBe(true);
    }
  });
  it('snaps day zoom to the first day, across a year edge', () => {
    const r = rangeOf(['2027-01-02'], '2027-01-03', 'day', 0);
    expect(new Date(`${r.from}T00:00:00Z`).getUTCDay()).toBe(0);
    expect(r.from < '2027-01-01').toBe(true);
    expect(daysBetween(r.from, '2027-01-02')).toBeGreaterThanOrEqual(7);
    expect(ticksOf(r, 'day', 0)[0]!.day).toBe(r.from);
    const sat = rangeOf(['2026-12-31'], '2027-01-03', 'week', 6);
    expect(new Date(`${sat.from}T00:00:00Z`).getUTCDay()).toBe(6);
    expect(ticksOf(sat, 'week', 6).every((t) => new Date(`${t.day}T00:00:00Z`).getUTCDay() === 6)).toBe(true);
  });
  it('snaps to the first of a month in month and quarter zoom', () => {
    expect(rangeOf(['2026-11-12'], TODAY, 'month').from.endsWith('-01')).toBe(true);
    expect(rangeOf(['2026-11-12'], TODAY, 'quarter').from.endsWith('-01')).toBe(true);
  });
  it('places days by pixels per day', () => {
    const r = { from: '2026-11-01', to: '2026-11-30', days: 30 };
    expect(xOf(r, '2026-11-03', 'day')).toBe(64);
    expect(widthOf('2026-11-01', '2026-11-03', 'day')).toBe(96);
    expect(xOf(r, '2026-11-11', 'quarter')).toBe(10);
  });
  it('gives ticks per zoom', () => {
    const r = { from: '2026-10-26', to: '2027-02-01', days: daysBetween('2026-10-26', '2027-02-01') + 1 };
    expect(ticksOf(r, 'week').every((t) => new Date(`${t.day}T00:00:00Z`).getUTCDay() === 1)).toBe(true);
    expect(ticksOf(r, 'month').map((t) => t.label)).toEqual(
      ['Nov 2026', 'Dec 2026', 'Jan 2027', 'Feb 2027'].slice(0, 4),
    );
    expect(ticksOf(r, 'quarter').map((t) => t.label)).toEqual(['Q4 2026', 'Q1 2027'].slice(1));
    expect(ticksOf(r, 'day')[0]!.label).toBe('26');
  });
});

describe('moveDates', () => {
  const cur = { startDate: '2026-11-10', targetDate: '2026-11-20' };
  it('moves both, or one edge', () => {
    expect(moveDates(cur, 'both', 3)).toEqual({ startDate: '2026-11-13', targetDate: '2026-11-23' });
    expect(moveDates(cur, 'target', -2)).toEqual({ startDate: '2026-11-10', targetDate: '2026-11-18' });
    expect(moveDates(cur, 'start', 2)).toEqual({ startDate: '2026-11-12', targetDate: '2026-11-20' });
  });
  it('never lets the start pass the target', () => {
    expect(moveDates(cur, 'start', 30)).toEqual({ startDate: '2026-11-20', targetDate: '2026-11-20' });
    expect(moveDates(cur, 'target', -30)).toEqual({ startDate: '2026-11-10', targetDate: '2026-11-10' });
  });
  it('moves the only date of a one-date project', () => {
    expect(moveDates({ startDate: null, targetDate: '2026-11-20' }, 'both', 2)).toEqual({
      startDate: null,
      targetDate: '2026-11-22',
    });
    expect(moveDates({ startDate: '2026-11-20', targetDate: null }, 'target', 2)).toEqual({
      startDate: '2026-11-22',
      targetDate: null,
    });
  });
  it('builds a patch of the changed fields only', () => {
    expect(datePatch(cur, { startDate: '2026-11-10', targetDate: '2026-11-18' })).toEqual({
      targetDate: '2026-11-18',
    });
  });
});

describe('isViolated (T76 #15)', () => {
  const a = { state: 'started', targetDate: '2026-11-20' } as const;
  it('is true only when the blocked start is strictly before the blocker target', () => {
    expect(isViolated(a, { state: 'planned', startDate: '2026-11-19' })).toBe(true);
    expect(isViolated(a, { state: 'planned', startDate: '2026-11-20' })).toBe(false);
    expect(isViolated(a, { state: 'planned', startDate: null })).toBe(false);
    expect(
      isViolated({ state: 'started', targetDate: null }, { state: 'planned', startDate: '2026-11-01' }),
    ).toBe(false);
    expect(isViolated({ ...a, state: 'completed' }, { state: 'planned', startDate: '2026-11-01' })).toBe(
      false,
    );
    expect(isViolated(a, { state: 'canceled', startDate: '2026-11-01' })).toBe(false);
  });
});

describe('cycles and groups', () => {
  it('makes bands in order with C labels', () => {
    const b = cycleBands([
      { id: 'b', number: 2, name: null, startsAt: '2026-11-16T09:00:00Z', endsAt: '2026-11-30T09:00:00Z' },
      { id: 'a', number: 1, name: null, startsAt: '2026-11-02T09:00:00Z', endsAt: '2026-11-16T09:00:00Z' },
    ]);
    expect(b.map((x) => [x.label, x.from, x.to])).toEqual([
      ['C1', '2026-11-02', '2026-11-15'],
      ['C2', '2026-11-16', '2026-11-29'],
    ]);
  });
  it('never lets two bands share a day (endsAt is exclusive)', () => {
    const [a, b] = cycleBands([
      { id: 'a', number: 1, name: null, startsAt: '2026-11-02T09:00:00Z', endsAt: '2026-11-16T09:00:00Z' },
      { id: 'b', number: 2, name: null, startsAt: '2026-11-16T09:00:00Z', endsAt: '2026-11-30T09:00:00Z' },
    ]);
    expect(a!.to < b!.from).toBe(true);
  });
  it('groups by lead and status, keeping order, none is one group', () => {
    const list = [
      P('a', { lead: { id: '1', username: 'x', name: 'Xa' } as Project['lead'] }),
      P('b'),
      P('c', { lead: { id: '1', username: 'x', name: 'Xa' } as Project['lead'] }),
    ];
    expect(groupRows(list, 'none')).toHaveLength(1);
    const g = groupRows(list, 'lead');
    expect(g.map((x) => [x.name, x.projects.map((p) => p.name)])).toEqual([
      ['Xa', ['a', 'c']],
      ['No lead', ['b']],
    ]);
    expect(groupRows(list, 'status').length).toBeGreaterThan(0);
  });
  it('orders status groups by the org order, unknown last (LAUN-369)', () => {
    const st = (id: string) => ({ id, name: id, kind: 'started', color: '#000' }) as Project['status'];
    const list = [P('a', { status: st('s3') }), P('b', { status: st('s1') }), P('c', { status: st('zz') })];
    // The page passes the index in the kind-sorted list (position alone repeats across kinds).
    const pos = new Map([
      ['s1', 0],
      ['s3', 1],
    ]);
    expect(groupRows(list, 'status', { statusPosition: pos }).map((g) => g.id)).toEqual(['s1', 's3', 'zz']);
    expect(groupRows(list, 'status').map((g) => g.id)).toEqual(['s3', 's1', 'zz']);
  });
  it('groups by the first initiative, no initiative last (LAUN-369)', () => {
    const list = [P('a'), P('b'), P('c')];
    const initiativesOf = new Map([
      [
        'b',
        [
          { id: 'i2', name: 'Two' },
          { id: 'i1', name: 'One' },
        ],
      ],
      ['c', [{ id: 'i2', name: 'Two' }]],
    ]);
    const g = groupRows(list, 'initiative', { initiativesOf });
    expect(g.map((x) => [x.name, x.projects.map((p) => p.name)])).toEqual([
      ['Two', ['b', 'c']],
      ['No initiative', ['a']],
    ]);
  });
  it('builds each dependency edge once from the per-project reads', () => {
    const ref = (id: string) => ({ project: { id } });
    const edges = edgesFromReads([
      { projectId: 'a', blocks: [ref('b')], blockedBy: [] },
      { projectId: 'b', blocks: [], blockedBy: [ref('a')] },
      { projectId: 'c', blocks: [], blockedBy: [ref('a')] },
    ]);
    expect(edges).toEqual([
      { blockerId: 'a', blockedId: 'b' },
      { blockerId: 'a', blockedId: 'c' },
    ]);
  });
});

describe('edgesFromReads names', () => {
  it('keeps the name of the other end from whichever read has it (LAUN-369)', () => {
    // a blocks b; only b is drawn, so only b's read exists: it names a. Then a's read arrives too and names b.
    const only = edgesFromReads([
      { projectId: 'b', blocks: [], blockedBy: [{ project: { id: 'a', name: 'Aye' } }] },
    ]);
    expect(only).toEqual([{ blockerId: 'a', blockedId: 'b', blockerName: 'Aye' }]);
    const both = edgesFromReads([
      { projectId: 'a', blocks: [{ project: { id: 'b', name: 'Bee' } }], blockedBy: [] },
      { projectId: 'b', blocks: [], blockedBy: [{ project: { id: 'a', name: 'Aye' } }] },
    ]);
    expect(both).toEqual([{ blockerId: 'a', blockedId: 'b', blockerName: 'Aye', blockedName: 'Bee' }]);
    expect(both).toHaveLength(1);
    // The other order merges the same way.
    const rev = edgesFromReads([
      { projectId: 'b', blocks: [], blockedBy: [{ project: { id: 'a', name: 'Aye' } }] },
      { projectId: 'a', blocks: [{ project: { id: 'b', name: 'Bee' } }], blockedBy: [] },
    ]);
    expect(rev).toEqual(both);
  });
});

describe('remembered view', () => {
  it('has timeline defaults and repairs bad values field by field', () => {
    const d = defaultView();
    expect(d.layout).toBe('table');
    expect(d.zoom).toBe('month');
    const v = parseView(
      JSON.stringify({
        layout: 'timeline',
        zoom: 'week',
        tlGroup: 'nope',
        tlShow: ['lead', 'x'],
        tlCycleTeam: 'ORB',
      }),
    );
    expect(v.layout).toBe('timeline');
    expect(v.zoom).toBe('week');
    expect(v.tlGroup).toBe('none');
    expect(v.tlShow).toEqual(['lead']);
    expect(v.tlCycleTeam).toBe('ORB');
    expect(parseView(JSON.stringify({ layout: 3, zoom: 9 })).zoom).toBe('month');
  });
});
