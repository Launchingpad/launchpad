import { describe, expect, it } from 'vitest';
import { emptyFilters } from '../issues/filters';
import { defaultColumns } from '../issues/viewPrefs';
import { defaultDisplay } from '../issues/displayOptions';
import { fromConfig, sameConfig, toConfig } from './viewConfig';

describe('view config (LAUN-253)', () => {
  const f = {
    ...emptyFilters,
    team: 'ORB',
    state: ['Todo', 'In Progress'],
    assignee: 'me',
    label: ['Bug'],
    priority: 2,
    q: ' crash ',
    view: 'board' as const,
    sort: 'priority' as const,
    group: 'assignee' as const,
  };

  it('stores a personal view whole and a workspace view as filters only', () => {
    const cols = { ...defaultColumns, hideEmpty: true, hidden: ['Done'] };
    const personal = toConfig(f, cols, 'personal');
    expect(personal).toEqual({
      version: 1,
      filters: {
        team: 'ORB',
        state: ['Todo', 'In Progress'],
        assignee: 'me',
        label: ['Bug'],
        priority: 2,
        q: 'crash',
      },
      layout: 'board',
      sort: 'priority',
      groupBy: 'assignee',
      hideEmpty: true,
      hiddenColumns: ['Done'],
    });
    expect(toConfig(f, cols, 'workspace')).toEqual({ version: 1, filters: personal.filters });
  });

  it('reads a config back, with the defaults for what is missing', () => {
    const back = fromConfig(toConfig(f, defaultColumns, 'personal'));
    expect(back.filters).toMatchObject({
      team: 'ORB',
      state: ['Todo', 'In Progress'],
      priority: 2,
      q: 'crash',
      view: 'board',
      group: 'assignee',
    });
    const bare = fromConfig({ version: 1 });
    expect(bare.filters).toEqual(emptyFilters);
  });

  it('drops values this build does not know', () => {
    const r = fromConfig({
      version: 1,
      filters: { state: [1, 'Todo'], priority: 9, team: 5 },
      layout: 'grid' as never,
      groupBy: 'cycle' as never,
    });
    expect(r.filters.state).toEqual(['Todo']);
    expect(r.filters.priority).toBeUndefined();
    expect(r.filters.team).toBeUndefined();
    expect(r.filters.view).toBe('list');
    expect(r.filters.group).toBe('state');
  });

  it('compares configs whatever the key order the server gives', () => {
    const a = toConfig(f, defaultColumns, 'workspace');
    const stored = fromConfig({
      version: 1,
      filters: {
        q: 'crash',
        priority: 2,
        label: ['Bug'],
        assignee: 'me',
        state: ['Todo', 'In Progress'],
        team: 'ORB',
      },
    });
    expect(sameConfig(a, toConfig(stored.filters, stored.columns, 'workspace'))).toBe(true);
  });
});

describe('sidebar views (LAUN-253)', () => {
  it('lists the caller own personal views first, then workspace views, 15 in all', async () => {
    const { sidebarViews } = await import('./sidebarViews');
    const v = (id: string, scope: 'personal' | 'workspace', ownerId = 'u1') =>
      ({ id, scope, ownerId, name: id }) as never;
    const items = [
      v('w1', 'workspace', 'u2'),
      v('p1', 'personal'),
      ...Array.from({ length: 20 }, (_, i) => v(`w${i + 2}`, 'workspace', 'u2')),
    ];
    const out = sidebarViews(items, 'u1');
    expect(out).toHaveLength(15);
    expect(out[0]!.id).toBe('p1');
    expect(out[1]!.id).toBe('w1');
    expect(sidebarViews(undefined, 'u1')).toEqual([]);
  });

  it('keeps the display options in a personal view only, and not the defaults (LAUN-365)', () => {
    const d = {
      ...defaultDisplay,
      group: 'cycle' as const,
      order: 'dueDate' as const,
      rowProps: ['id'] as never,
    };
    const f = { ...emptyFilters, team: 'ORB', view: 'board' as const };
    const personal = toConfig(f, defaultColumns, 'personal', d);
    expect(personal.display).toEqual({ group: 'cycle', order: 'dueDate', rowProps: ['id'] });
    expect(toConfig(f, defaultColumns, 'workspace', d).display).toBeUndefined();
    expect(toConfig(f, defaultColumns, 'personal', defaultDisplay).display).toBeUndefined();
    expect(fromConfig(personal).display).toMatchObject({
      group: 'cycle',
      order: 'dueDate',
      rowProps: ['id'],
    });
    expect(fromConfig({ version: 1 }).display).toEqual(defaultDisplay);
    expect(fromConfig({ version: 1, display: { group: 'bogus' } as never }).display).toEqual(defaultDisplay);
  });

  it('keeps the delegate group on the device: a saved view never holds groupBy delegate', () => {
    const cols = { ...defaultColumns };
    const c = toConfig({ ...emptyFilters, group: 'delegate' as const }, cols, 'personal');
    expect(c.groupBy).toBeUndefined();
    expect(toConfig({ ...emptyFilters, group: 'assignee' as const }, cols, 'personal').groupBy).toBe(
      'assignee',
    );
  });
});
