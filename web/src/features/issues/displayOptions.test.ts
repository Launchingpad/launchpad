import { beforeEach, describe, expect, it } from 'vitest';
import { spendSelection } from './Swimlanes';
import { makeIssue } from '../../test/mockApi';
import {
  cleanDisplay,
  DEFAULT_CARD_PROPS,
  DEFAULT_ROW_PROPS,
  defaultDisplay,
  displayKey,
  estimateTotal,
  extraGroups,
  fromServerDisplay,
  filterIssues,
  isDefaultDisplay,
  laneGroups,
  cycleLabel,
  MAX_PLACES,
  orderIssues,
  readDisplay,
  reconcileDisplay,
  saveDisplay,
  toServerDisplay,
} from './displayOptions';

// LAUN-289: the display options as data (decisions-T85-display-options.md).

const D = { ...defaultDisplay };
const ids = (xs: { identifier: string }[]) => xs.map((i) => i.identifier);

describe('cleanDisplay', () => {
  it('reads defaults from junk and drops values outside the allowed sets', () => {
    expect(cleanDisplay(null)).toEqual(defaultDisplay);
    expect(cleanDisplay('x')).toEqual(defaultDisplay);
    const c = cleanDisplay({
      order: 'evil',
      group: 'label',
      reverse: 'yes',
      completedDays: 5,
      rowProps: ['updated', 'id', 'nope', 'id'],
      cardProps: 'x',
    });
    expect(c.order).toBe('default');
    expect(c.group).toBe('default');
    expect(c.reverse).toBe(false);
    expect(c.completedDays).toBe(0);
    expect(c.rowProps).toEqual(['id', 'updated']); // canonical order, unique, known only
    expect(c.cardProps).toEqual(DEFAULT_CARD_PROPS);
  });
  it('a list of unknown properties falls back to the defaults; an empty list stays empty', () => {
    const c = cleanDisplay({ rowProps: ['x', 'y'], cardProps: [] });
    expect(c.rowProps).toEqual(DEFAULT_ROW_PROPS);
    expect(c.cardProps).toEqual([]);
  });
  it('keeps a valid choice', () => {
    const c = cleanDisplay({
      order: 'dueDate',
      group: 'team',
      reverse: true,
      completedDays: 30,
      hideSubIssues: true,
    });
    expect(c).toMatchObject({
      order: 'dueDate',
      group: 'team',
      reverse: true,
      completedDays: 30,
      hideSubIssues: true,
    });
    expect(isDefaultDisplay(c)).toBe(false);
    expect(isDefaultDisplay(defaultDisplay)).toBe(true);
    expect(defaultDisplay.rowProps).toEqual(DEFAULT_ROW_PROPS);
  });
});

describe('filterIssues', () => {
  const parent = { id: 'p', identifier: 'ORB-9', title: 'Parent' };
  it('hides sub-issues only when asked', () => {
    const xs = [makeIssue(1), makeIssue(2, { parent })];
    expect(filterIssues(xs, D)).toBe(xs);
    expect(ids(filterIssues(xs, { ...D, hideSubIssues: true }))).toEqual(['ORB-1']);
  });
  it('hides completed or canceled issues finished before the cutoff, keeps open ones', () => {
    const now = Date.parse('2026-11-19T00:00:00Z');
    const xs = [
      makeIssue(1, { completedAt: '2026-11-18T00:00:00Z' }),
      makeIssue(2, { completedAt: '2026-09-01T00:00:00Z' }),
      makeIssue(3, { canceledAt: '2026-09-01T00:00:00Z' }),
      makeIssue(4),
    ];
    expect(ids(filterIssues(xs, { ...D, completedDays: 30 }, now))).toEqual(['ORB-1', 'ORB-4']);
    expect(ids(filterIssues(xs, { ...D, completedDays: 90 }, now))).toEqual([
      'ORB-1',
      'ORB-2',
      'ORB-3',
      'ORB-4',
    ]);
  });
});

describe('orderIssues', () => {
  const xs = [
    makeIssue(1, { title: 'b item 10', dueDate: '2026-12-01' }),
    makeIssue(2, { title: 'a item', dueDate: null }),
    makeIssue(3, { title: 'b item 2', dueDate: '2026-11-01' }),
  ];
  it('title is natural and case-insensitive; reverse flips it', () => {
    expect(ids(orderIssues(xs, { ...D, order: 'title' }))).toEqual(['ORB-2', 'ORB-3', 'ORB-1']);
    expect(ids(orderIssues(xs, { ...D, order: 'title', reverse: true }))).toEqual([
      'ORB-1',
      'ORB-3',
      'ORB-2',
    ]);
  });
  it('due date: no date is last, also when reversed', () => {
    expect(ids(orderIssues(xs, { ...D, order: 'dueDate' }))).toEqual(['ORB-3', 'ORB-1', 'ORB-2']);
    expect(ids(orderIssues(xs, { ...D, order: 'dueDate', reverse: true }))).toEqual([
      'ORB-1',
      'ORB-3',
      'ORB-2',
    ]);
  });
  it('status follows the state type, then the name', () => {
    const st = (type: string, name: string) => ({ id: name, name, type, color: '#fff' }) as never;
    const ys = [
      makeIssue(1, { state: st('completed', 'Done') }),
      makeIssue(2, { state: st('started', 'In Progress') }),
      makeIssue(3, { state: st('unstarted', 'Todo') }),
    ];
    expect(ids(orderIssues(ys, { ...D, order: 'status' }))).toEqual(['ORB-3', 'ORB-2', 'ORB-1']);
  });
  it('status uses the state POSITION inside one type, as the columns do', () => {
    const st = (name: string) => ({ id: name, name, type: 'started', color: '#fff' }) as never;
    const ys = [makeIssue(1, { state: st('Dev') }), makeIssue(2, { state: st('Review') })];
    const pos = new Map([
      ['Review', 1],
      ['Dev', 2],
    ]);
    expect(ids(orderIssues(ys, { ...D, order: 'status' }))).toEqual(['ORB-1', 'ORB-2']); // no positions: by name
    expect(ids(orderIssues(ys, { ...D, order: 'status' }, pos))).toEqual(['ORB-2', 'ORB-1']);
    expect(ids(orderIssues(ys, { ...D, order: 'status', reverse: true }, pos))).toEqual(['ORB-1', 'ORB-2']);
  });
  it('default order with reverse flips a copy and never changes the input', () => {
    const copy = [...xs];
    expect(ids(orderIssues(xs, { ...D, reverse: true }))).toEqual(['ORB-3', 'ORB-2', 'ORB-1']);
    expect(xs).toEqual(copy);
    expect(orderIssues(xs, D)).toBe(xs);
  });
});

describe('extraGroups', () => {
  it('none is one group holding everything', () => {
    const xs = [makeIssue(1), makeIssue(2)];
    const g = extraGroups('none', xs);
    expect(g).toHaveLength(1);
    expect(g[0]!.issues).toHaveLength(2);
  });
  it('team groups by team, A to Z', () => {
    const b = { id: 't2', key: 'AAA', name: 'Alpha' };
    const g = extraGroups('team', [makeIssue(1), makeIssue(2, { team: b })]);
    expect(g.map((x) => x.name)).toEqual(['Alpha', 'Orbit']);
  });
  it('parent groups by parent, "No parent" last, and no group is a drop target', () => {
    const parent = { id: 'p', identifier: 'ORB-9', title: 'Parent' };
    const g = extraGroups('parent', [makeIssue(1), makeIssue(2, { parent })]);
    expect(g.map((x) => x.name)).toEqual(['ORB-9 Parent', 'No parent']);
    expect(g.every((x) => x.kind === undefined && x.value === undefined)).toBe(true);
  });
});

describe('storage', () => {
  const K = displayKey('orbit', 'u1');
  beforeEach(() => localStorage.clear());
  it('round-trips a place, and the defaults leave no entry', () => {
    saveDisplay(K, 'team:orb', { ...D, order: 'title' });
    expect(readDisplay(K, 'team:orb').order).toBe('title');
    expect(readDisplay(K, 'all')).toEqual(defaultDisplay);
    saveDisplay(K, 'team:orb', D);
    expect(localStorage.getItem(K)).toBeNull();
  });
  it('keeps at most 100 places, the oldest go first', () => {
    for (let i = 0; i < MAX_PLACES + 5; i++) saveDisplay(K, `p${i}`, { ...D, reverse: true }, i + 1);
    const all = JSON.parse(localStorage.getItem(K)!) as Record<string, unknown>;
    expect(Object.keys(all)).toHaveLength(MAX_PLACES);
    expect(all.p0).toBeUndefined();
    expect(all[`p${MAX_PLACES + 4}`]).toBeDefined();
  });
  it('a corrupt blob reads as the defaults', () => {
    localStorage.setItem(K, '{not json');
    expect(readDisplay(K, 'x')).toEqual(defaultDisplay);
  });
});

describe('group by cycle (LAUN-365)', () => {
  const issues = [
    makeIssue(1, { cycleId: 'c1' }),
    makeIssue(2, { cycleId: 'c2' }),
    makeIssue(3),
    makeIssue(4, { cycleId: 'c2' }),
  ];
  const lookups = {
    cycles: new Map([
      ['c1', { name: 'Cycle 1', team: 'ORB', number: 1 }],
      ['c2', { name: 'Sprint 2', team: 'ORB', number: 2 }],
    ]),
  };
  it('groups by cycle, newest first, issues with none last', () => {
    const g = extraGroups('cycle', issues, lookups);
    expect(g.map((x) => x.name)).toEqual(['Sprint 2', 'Cycle 1', 'No cycle']);
    expect(g.map((x) => ids(x.issues))).toEqual([['ORB-2', 'ORB-4'], ['ORB-1'], ['ORB-3']]);
  });
  it('a group with no known name gets a stable, unique header and goes after the known ones', () => {
    const two = [
      makeIssue(1, { cycleId: 'aaaa-111111' }),
      makeIssue(2, { cycleId: 'bbbb-222222' }),
      makeIssue(3, { cycleId: 'c1' }),
    ];
    const c = extraGroups('cycle', two, lookups).map((x) => x.name);
    expect(c).toEqual(['Cycle 1', 'Cycle …111111', 'Cycle …222222']);
    expect(new Set(c).size).toBe(3);
  });
  it('names the team in a cycle group when the page holds two teams', () => {
    const two = [
      makeIssue(1, { cycleId: 'c1' }),
      makeIssue(2, { cycleId: 'c2', team: { id: 't2', key: 'WEB', name: 'Web' } }),
    ];
    expect(extraGroups('cycle', two, lookups).map((x) => x.name)).toEqual(['WEB Sprint 2', 'ORB Cycle 1']);
  });
});

describe('estimate totals (LAUN-365)', () => {
  it('adds the estimates and ignores issues with none', () => {
    expect(estimateTotal([makeIssue(1, { estimate: 3 }), makeIssue(2), makeIssue(3, { estimate: 5 })])).toBe(
      8,
    );
    expect(estimateTotal([])).toBe(0);
  });
});

describe('the server copy (LAUN-365)', () => {
  const chosen = { ...D, order: 'title' as const, group: 'cycle' as const, completedDays: 30, cardProps: [] };
  it('sends only what differs from the defaults and reads it back', () => {
    expect(toServerDisplay(D)).toEqual({});
    const wire = toServerDisplay(chosen);
    expect(wire).toEqual({ order: 'title', group: 'cycle', completedDays: 30, cardProps: [] });
    expect(fromServerDisplay(wire)).toEqual(chosen);
    expect(fromServerDisplay({ rowProps: null, cardProps: null })).toEqual(defaultDisplay);
  });
  it('the newer side wins per place and what only this device holds is pushed', () => {
    const key = displayKey('orbit', 'u1');
    saveDisplay(key, 'all', chosen, 100);
    saveDisplay(key, 'mine', { ...D, reverse: true }, 100);
    saveDisplay(key, 'team:orb', { ...D, hideSubIssues: true }, 500);
    const r = reconcileDisplay(key, [
      { place: 'all', display: { order: 'status' }, at: 200 }, // newer on the server: adopted
      { place: 'team:orb', display: {}, at: 100 }, // older on the server: pushed
      { place: 'new', display: { group: 'team' }, at: 50 }, // unknown here: adopted
    ]);
    expect(r.changed).toBe(true);
    expect(r.push.sort()).toEqual(['mine', 'team:orb']);
    expect(readDisplay(key, 'all')).toMatchObject({ order: 'status', group: 'default' });
    expect(readDisplay(key, 'new').group).toBe('team');
    expect(readDisplay(key, 'team:orb').hideSubIssues).toBe(true);
    // A second merge of the same data changes nothing.
    expect(reconcileDisplay(key, [{ place: 'all', display: { order: 'status' }, at: 200 }]).changed).toBe(
      false,
    );
  });
  it('a never-synced server row (display null or absent) never clears a local choice and asks for a push', () => {
    // The upgrade case: a step-1 user holds a local choice; every old server row reads display null, even with a newer `at`.
    const key = displayKey('orbit', 'u1');
    saveDisplay(key, 'all', chosen, 100);
    saveDisplay(key, 'mine', { ...D, reverse: true }, 100);
    const r = reconcileDisplay(key, [
      { place: 'all', display: null, at: 9_000_000_000_000 },
      { place: 'mine', at: 9_000_000_000_000 }, // an older server: no field at all
      { place: 'empty', display: null, at: 5 },
    ]);
    expect(r.changed).toBe(false);
    expect(r.push.sort()).toEqual(['all', 'mine']);
    expect(readDisplay(key, 'all')).toMatchObject({ order: 'title', group: 'cycle' });
    expect(readDisplay(key, 'mine').reverse).toBe(true);
  });
  it('a server value equal to the defaults clears an older local choice', () => {
    const key = displayKey('orbit', 'u1');
    saveDisplay(key, 'all', chosen, 100);
    expect(reconcileDisplay(key, [{ place: 'all', display: {}, at: 300 }]).changed).toBe(true);
    expect(readDisplay(key, 'all')).toEqual(defaultDisplay);
  });
});

describe('LAUN-401: swimlanes and the cycle property', () => {
  const a = makeIssue(1, { cycleId: 'c1', priority: 2, priorityLabel: 'High' });
  const b = makeIssue(2, { priority: 0, priorityLabel: 'No priority' });
  const c = makeIssue(3, { cycleId: 'c1', priority: 1, priorityLabel: 'Urgent' });
  it('lanes are a display option: default none, junk is dropped, the wire form carries only a chosen lane', () => {
    expect(defaultDisplay.lanes).toBe('none');
    expect(cleanDisplay({ lanes: 'state' }).lanes).toBe('none');
    expect(cleanDisplay({ lanes: 'cycle' }).lanes).toBe('cycle');
    expect(toServerDisplay(defaultDisplay)).toEqual({});
    expect(toServerDisplay({ ...D, lanes: 'priority' })).toEqual({ lanes: 'priority' });
    expect(isDefaultDisplay({ ...D, lanes: 'team' })).toBe(false);
    expect(fromServerDisplay({ lanes: 'assignee' }).lanes).toBe('assignee');
  });
  it('priority lanes run urgent to low, then no priority', () => {
    expect(laneGroups('priority', [a, b, c]).map((g) => g.name)).toEqual(['Urgent', 'High', 'No priority']);
  });
  it('assignee lanes put unassigned last', () => {
    const named = makeIssue(4, { assignee: { id: 'u1', username: 'zed', name: 'Zed' } as never });
    expect(laneGroups('assignee', [b, named]).map((g) => g.name)).toEqual(['Zed', 'Unassigned']);
  });
  it('cycle lanes reuse the cycle group', () => {
    const gs = laneGroups('cycle', [a, b, c]);
    expect(gs.map((g) => g.issues.length)).toEqual([2, 1]);
  });
  it('the cycle property reads the name, or the end of the id', () => {
    const names = new Map([['c1', { name: 'Sprint 1', team: 'ORB', number: 1 }]]);
    expect(cycleLabel(a, names)).toBe('Sprint 1');
    expect(cycleLabel(a)).toMatch(/^Cycle …/);
    expect(cleanDisplay({ rowProps: ['cycle', 'id'] }).rowProps).toEqual(['id', 'cycle']);
  });
});

describe('LAUN-401: spendSelection', () => {
  const sel = new Set(['a', 'b', 'c']);
  it('without lanes a drop spends the whole selection', () => {
    expect(spendSelection(sel, [{ id: 'a' }], false).size).toBe(0);
  });
  it('with lanes only the moved cards leave the selection', () => {
    expect([...spendSelection(sel, [{ id: 'a' }, { id: 'b' }], true)]).toEqual(['c']);
  });
});
