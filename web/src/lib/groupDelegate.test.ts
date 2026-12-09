import { describe, expect, it } from 'vitest';
import { boardGroups, groupKeyOf, NONE_KEY } from './group';
import type { Issue } from '../api/types';

// LAUN-389: the board can group by delegate.
const issue = (id: string, delegate: { username: string; name: string } | null) =>
  ({
    id,
    identifier: id,
    delegate,
    assignee: null,
    labels: [],
    priority: 0,
    state: { name: 'Todo', type: 'unstarted', color: '#fff' },
  }) as unknown as Issue;

describe('group by delegate', () => {
  it('has a column per agent and a No delegate column last', () => {
    const bot = { username: 'bot', name: 'Bot', id: 'u1' };
    const src = {
      states: [],
      members: [
        { username: 'chen', name: 'Chen', isAgent: false },
        { username: 'bot', name: 'Bot', isAgent: true },
      ],
      labels: [],
      projects: [],
    };
    const [a1, a2] = [issue('A-1', bot), issue('A-2', null)] as [Issue, Issue];
    const issues = [a1, a2];
    expect(groupKeyOf('delegate', a1)).toBe('bot');
    expect(groupKeyOf('delegate', a2)).toBe(NONE_KEY);
    const cols = boardGroups('delegate', issues, src, 'updated');
    expect(cols.map((c) => c.key)).toEqual(['bot', NONE_KEY]);
    expect(cols[1]?.name).toBe('No delegate');
    expect(cols[0]?.issues).toHaveLength(1);
  });
});
