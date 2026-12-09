import { describe, expect, it } from 'vitest';
import type { Project } from '../../api/types';
import { sortBy } from './projectsView';

// LAUN-375 (decisions-T127 #2): the project list sort by lead orders by the name the viewer sees.
const P = (name: string, lead: { username: string; name: string } | null) =>
  ({
    id: name,
    name,
    lead: lead ? { id: lead.username, ...lead } : null,
    status: { name: 'x' },
    state: 'planned',
  }) as unknown as Project;

const list = [
  P('p1', { username: 'amy', name: 'Zoe Zed' }),
  P('p2', { username: 'zed', name: 'Amy Ash' }),
  P('p3', null),
];
const names = (l: Project[]) => l.map((p) => p.name);

describe('sort by lead follows the names setting', () => {
  it('orders by full name by default', () => {
    expect(names(sortBy(list, 'lead', 'asc', '2026-01-01'))).toEqual(['p2', 'p1', 'p3']);
  });
  it('orders by username in username mode, a missing lead last both ways', () => {
    expect(names(sortBy(list, 'lead', 'asc', '2026-01-01', 'username'))).toEqual(['p1', 'p2', 'p3']);
    expect(names(sortBy(list, 'lead', 'desc', '2026-01-01', 'username'))).toEqual(['p2', 'p1', 'p3']);
  });
});
