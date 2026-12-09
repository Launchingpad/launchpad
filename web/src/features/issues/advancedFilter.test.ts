import { describe, expect, it } from 'vitest';
import {
  MAX_URL_BYTES,
  droppedRules,
  encodedLength,
  filterProblem,
  flatRules,
  summarize,
  fromDraft,
  isFilterNode,
  parseFilterJson,
  rootDraft,
  ruleCount,
  toDraft,
  type FilterNode,
} from './advancedFilter';
import { activeFilterCount, emptyFilters, parseFilters, toApiQuery, writeFilters } from './filters';
import { filtersObject, fromConfig, toConfig } from '../views/viewConfig';
import { defaultColumns } from './viewPrefs';

const adv: FilterNode = {
  and: [
    {
      or: [
        { field: 'assignee', op: 'in', value: ['me', 'none'] },
        { field: 'priority', op: 'in', value: [1, 2] },
      ],
    },
    { not: { field: 'label', op: 'any', value: ['wontfix'] } },
    { field: 'dueDate', op: 'quarter', value: '2026-Q4' },
    { field: 'blocked', op: 'is', value: true },
    { field: 'createdAt', op: 'unset' },
  ],
};

describe('advanced filter (LAUN-288)', () => {
  it('round-trips through the URL', () => {
    const f = { ...emptyFilters, team: 'ORB', state: ['Todo'], adv };
    const sp = writeFilters(f);
    expect(sp.get('f')).toBe(JSON.stringify(adv));
    expect(parseFilters(new URLSearchParams(sp.toString()))).toEqual(f);
    expect(writeFilters(emptyFilters).has('f')).toBe(false);
  });
  it('drops a bad f instead of sending it', () => {
    for (const bad of [
      '{',
      '[]',
      '{"field":"nope","op":"in"}',
      '{"and":[]}',
      '{"field":"assignee","op":"before"}',
    ]) {
      expect(parseFilters(new URLSearchParams({ f: bad })).adv).toBeUndefined();
    }
    expect(parseFilterJson('x'.repeat(20000))).toBeUndefined();
  });
  it('keeps the depth and node caps', () => {
    let n: unknown = { field: 'priority', op: 'in', value: [1] };
    for (let i = 0; i < 3; i++) n = { and: [n] };
    expect(isFilterNode(n)).toBe(true);
    expect(isFilterNode({ and: [n] })).toBe(false); // five deep
    const many = { or: Array.from({ length: 21 }, () => ({ field: 'blocked', op: 'is', value: true })) };
    expect(isFilterNode(many)).toBe(false);
  });
  it('sends the filter as JSON text, and counts it as one filter', () => {
    const f = { ...emptyFilters, adv };
    expect(toApiQuery(f).filter).toBe(JSON.stringify(adv));
    expect(toApiQuery(emptyFilters)).not.toHaveProperty('filter');
    expect(activeFilterCount(f)).toBe(1);
    expect(ruleCount(adv)).toBe(6);
  });
  it('is kept in a saved view', () => {
    const f = { ...emptyFilters, adv, q: 'x' };
    expect(filtersObject(f)).toMatchObject({ adv, q: 'x' });
    const back = fromConfig(toConfig(f, defaultColumns, 'workspace'));
    expect(back.filters.adv).toEqual(adv);
    expect(
      fromConfig({ version: 1, filters: { adv: { field: 'zzz', op: 'in' } } }).filters.adv,
    ).toBeUndefined();
  });
  it('converts a filter to the editor draft and back', () => {
    const back = fromDraft(rootDraft(adv));
    expect(back).toEqual(adv);
    // A bare rule is edited as a group of one and comes back as the rule.
    const rule: FilterNode = { field: 'estimate', op: 'gt', value: 3 };
    expect(rootDraft(rule)).toMatchObject({ kind: 'and' });
    expect(fromDraft(rootDraft(rule))).toEqual(rule);
    // None of (a, b) is not(or).
    const none: FilterNode = {
      not: {
        or: [
          { field: 'blocked', op: 'is', value: true },
          { field: 'duplicate', op: 'is', value: true },
        ],
      },
    };
    expect(toDraft(none)).toMatchObject({ kind: 'none' });
    expect(fromDraft(toDraft(none))).toEqual(none);
  });
  it('leaves out a rule with no value', () => {
    expect(
      fromDraft({ kind: 'and', children: [{ kind: 'rule', field: 'assignee', op: 'in', text: ' ' }] }),
    ).toBeUndefined();
    expect(
      fromDraft({ kind: 'and', children: [{ kind: 'rule', field: 'priority', op: 'in', text: '1, 3' }] }),
    ).toEqual({ field: 'priority', op: 'in', value: [1, 3] });
  });
  it('keeps a long filter out of the URL, and says what a none group costs', () => {
    const long: FilterNode = {
      field: 'assignee',
      op: 'in',
      value: Array.from({ length: 100 }, (_, i) => `person-number-${i}-with-a-long-name`),
    };
    expect(encodedLength(long)).toBeGreaterThan(MAX_URL_BYTES);
    expect(writeFilters({ ...emptyFilters, adv: long }).has('f')).toBe(false);
    const rule = { field: 'blocked', op: 'is', value: true };
    // none of(none of(none of(rule))) is six levels: not, or, not, or, not, or, rule.
    expect(filterProblem({ not: { or: [{ not: { or: [{ not: { or: [rule] } }] } }] } })).toMatch(/deeper/);
    expect(
      filterProblem({
        and: [
          { field: 'query', op: 'contains', value: 'a' },
          { field: 'query', op: 'contains', value: 'b' },
          { field: 'query', op: 'contains', value: 'c' },
          { field: 'query', op: 'contains', value: 'd' },
        ],
      }),
    ).toMatch(/text rules/);
  });
  it('writes the flat parameters as rules for a POST search, and summarises', () => {
    expect(flatRules({ team: 'ORB', state: 'Todo, Done', priority: 2, blocked: false })).toEqual([
      { field: 'team', op: 'in', value: ['ORB'] },
      { field: 'state', op: 'in', value: ['Todo', 'Done'] },
      { field: 'priority', op: 'in', value: [2] },
      { field: 'blocked', op: 'is', value: false },
    ]);
    expect(summarize(adv)).toContain('Assignee is either of me, none or Priority is either of 1, 2');
    expect(
      droppedRules({ kind: 'and', children: [{ kind: 'rule', field: 'label', op: 'any', text: '' }] }),
    ).toEqual(['Label has any of']);
  });
});
