import { describe, expect, it } from 'vitest';
import {
  axisUnit,
  burnupQueries,
  burnupSeries,
  defaultState,
  formatDuration,
  formatValue,
  listLink,
  parseState,
  periodEnd,
  queryFullyRead,
  scatterModel,
  scatterNext,
  tableRows,
  ticks,
  toApiQuery,
  toCsv,
  writeState,
  type Insights,
  type InsightStats,
} from './insightsModel';

const st = (over: Partial<InsightStats> = {}): InsightStats => ({
  count: 0,
  sum: 0,
  avg: null,
  min: null,
  max: null,
  p25: null,
  p50: null,
  p75: null,
  p90: null,
  p95: null,
  ...over,
});

const data = (over: Partial<Insights> = {}): Insights => ({
  measure: 'cycleTime',
  unit: 'seconds',
  slice: 'assignee',
  segment: 'priority',
  bucket: null,
  cumulative: false,
  timeZone: 'UTC',
  rows: 3,
  total: st({
    count: 3,
    sum: 626400,
    avg: 208800,
    min: 21600,
    max: 432000,
    p25: 21600,
    p50: 172800,
    p75: 432000,
    p90: 432000,
    p95: 432000,
  }),
  slices: [
    {
      key: 'u1',
      label: '=cmd|Ann, "the" one',
      color: null,
      ref: 'ann',
      stats: st({ count: 2, sum: 194400, avg: 97200, min: 21600, max: 172800, p50: 21600 }),
      segments: [{ key: '1', stats: st({ count: 1, sum: 172800, p50: 172800 }) }],
    },
  ],
  segments: [{ key: '1', label: 'Urgent', color: null, ref: '1' }],
  points: [
    { id: 'i1', identifier: 'ORB-1', at: '2026-11-05T10:00:00Z', value: 172800, slice: 'u1', segment: '1' },
    { id: 'i2', identifier: 'ORB-2', at: '2026-11-09T12:00:00Z', value: 432000, slice: 'u1', segment: '1' },
  ],
  capped: [],
  ...over,
});

describe('formatDuration and formatValue', () => {
  it('shows the two largest units', () => {
    expect(formatDuration(30)).toBe('30s');
    expect(formatDuration(21600)).toBe('6h');
    expect(formatDuration(172800)).toBe('2d');
    expect(formatDuration(561600)).toBe('6d 12h');
    expect(formatDuration(5400)).toBe('1h 30m');
    expect(formatDuration(2700)).toBe('45m');
  });
  it('formats by measure', () => {
    expect(formatValue('count', 7)).toBe('7');
    expect(formatValue('cycleTime', 172800)).toBe('2d');
    expect(formatValue('leadTime', null)).toBe('–');
  });
});

describe('the URL state', () => {
  it('round-trips and leaves defaults out', () => {
    expect(writeState(defaultState).toString()).toBe('');
    const s = parseState(
      new URLSearchParams(
        'measure=estimate&slice=created&segment=priority&bucket=month&cumulative=true&team=ORB&stateType=completed,nope&priority=2&createdFrom=2026-11-01&includeArchived=true',
      ),
    );
    expect(s).toMatchObject({
      measure: 'estimate',
      slice: 'created',
      segment: 'priority',
      bucket: 'month',
      cumulative: true,
      team: 'ORB',
      stateType: ['completed'],
      priority: 2,
      createdFrom: '2026-11-01',
      includeArchived: true,
    });
    expect(parseState(writeState(s))).toEqual(s);
  });
  it('drops a bad value, a segment equal to the slice, and a running total off a period', () => {
    const s = parseState(
      new URLSearchParams('measure=zzz&slice=team&segment=team&cumulative=true&priority=9&createdFrom=bad'),
    );
    expect(s.measure).toBe('count');
    expect(s.segment).toBe('none');
    expect(s.cumulative).toBe(false);
    expect(s.priority).toBeUndefined();
    expect(s.createdFrom).toBeUndefined();
  });
  it('drops a running total for a time measure', () => {
    const q = 'slice=created&cumulative=true';
    expect(parseState(new URLSearchParams(`${q}&measure=count`)).cumulative).toBe(true);
    expect(parseState(new URLSearchParams(`${q}&measure=estimate`)).cumulative).toBe(true);
    expect(parseState(new URLSearchParams(`${q}&measure=leadTime`)).cumulative).toBe(false);
    expect(
      toApiQuery({ ...defaultState, measure: 'age', slice: 'created', cumulative: true }),
    ).not.toHaveProperty('cumulative');
  });
  it('asks for points on a time measure only, and sends the bucket for a period', () => {
    expect(toApiQuery({ ...defaultState, measure: 'count' })).toEqual({
      measure: 'count',
      slice: 'stateType',
    });
    expect(
      toApiQuery({ ...defaultState, measure: 'age', slice: 'created', bucket: 'day', team: 'ORB' }),
    ).toEqual({
      measure: 'age',
      slice: 'created',
      bucket: 'day',
      points: true,
      team: 'ORB',
    });
  });
});

describe('the table and the CSV', () => {
  it('has a row per slice and per slice and segment', () => {
    const rows = tableRows(data());
    expect(rows.map((r) => [r.label, r.segment])).toEqual([
      ['=cmd|Ann, "the" one', null],
      ['=cmd|Ann, "the" one', 'Urgent'],
    ]);
  });
  it('writes seconds, quotes a comma and a quote, and defuses a formula', () => {
    const csv = toCsv(data());
    const lines = csv.trim().split('\r\n');
    expect(lines[0]).toBe('slice_by,segment_by,group,segment,count,sum,avg,min,p25,p50,p75,p90,p95,max,unit');
    expect(lines[1]).toBe(
      'assignee,priority,Total,,3,626400,208800,21600,21600,172800,432000,432000,432000,432000,seconds',
    );
    expect(
      lines[2]!.startsWith(
        `assignee,priority,"'=cmd|Ann, ""the"" one",,2,194400,97200,21600,,21600,,,,172800,seconds`,
      ),
    ).toBe(true);
    expect(csv.endsWith('\r\n')).toBe(true);
  });
});

describe('links', () => {
  const s = { ...defaultState, team: 'ORB', priority: 2 };
  it('opens the issue list with the page filters and the group', () => {
    expect(listLink('orbit', s, 'assignee', 'ann')).toBe('/orbit/issues?team=ORB&priority=2&assignee=ann');
    expect(listLink('orbit', defaultState, 'label', 'bug')).toBe('/orbit/issues?label=bug');
    expect(listLink('orbit', defaultState, 'project', 'none')).toBe('/orbit/issues?project=none');
  });
  it('carries the status type and date filters of the page in the list filter', () => {
    const f = (url: string | null) => JSON.parse(new URL(url!, 'http://x').searchParams.get('f')!);
    expect(f(listLink('orbit', { ...s, stateType: ['completed'] }, 'assignee', 'ann'))).toEqual({
      field: 'stateType',
      op: 'in',
      value: ['completed'],
    });
    expect(
      f(
        listLink(
          'orbit',
          { ...s, createdFrom: '2026-11-01', createdTo: '2026-12-01', completedFrom: '2026-11-10' },
          'assignee',
          'ann',
        ),
      ),
    ).toEqual({
      and: [
        { field: 'createdAt', op: 'after', value: '2026-11-01' },
        { field: 'createdAt', op: 'before', value: '2026-12-01' },
        { field: 'completedAt', op: 'after', value: '2026-11-10' },
      ],
    });
    // The flat parameters stay flat next to it.
    expect(listLink('orbit', { ...s, stateType: ['started'] }, 'assignee', 'ann')).toContain('assignee=ann');
  });
  it('has no link where the list would show fewer issues than the bar counted', () => {
    expect(listLink('orbit', { ...s, includeArchived: true }, 'assignee', 'ann')).toBeNull();
  });
  it('opens the list for a status type, a creator and a cycle through the list filter', () => {
    const f = (url: string | null) => JSON.parse(new URL(url!, 'http://x').searchParams.get('f')!);
    expect(f(listLink('orbit', defaultState, 'stateType', 'started'))).toEqual({
      field: 'stateType',
      op: 'in',
      value: ['started'],
    });
    expect(f(listLink('orbit', defaultState, 'creator', 'ann'))).toEqual({
      field: 'createdBy',
      op: 'in',
      value: ['ann'],
    });
    expect(f(listLink('orbit', defaultState, 'cycle', 'c1'))).toEqual({
      field: 'cycle',
      op: 'in',
      value: ['c1'],
    });
    expect(listLink('orbit', defaultState, 'creator', null)).toBeNull();
    expect(listLink('orbit', defaultState, 'cycle', null)).toBeNull();
  });
  describe('a period', () => {
    const per = (key: string, bucket: 'day' | 'week' | 'month', over = {}) => ({
      key,
      bucket,
      timeZone: 'UTC',
      cumulative: false,
      ...over,
    });
    const f = (url: string | null) => JSON.parse(new URL(url!, 'http://x').searchParams.get('f')!);
    it('becomes a date range on created or completed', () => {
      expect(f(listLink('orbit', defaultState, 'created', null, per('2026-11-02', 'week')))).toEqual({
        and: [
          { field: 'createdAt', op: 'after', value: '2026-11-02' },
          { field: 'createdAt', op: 'before', value: '2026-11-09' },
        ],
      });
      expect(f(listLink('orbit', defaultState, 'completed', null, per('2026-12-01', 'month')))).toEqual({
        and: [
          { field: 'completedAt', op: 'after', value: '2026-12-01' },
          { field: 'completedAt', op: 'before', value: '2027-01-01' },
        ],
      });
      expect(periodEnd('2026-02-28', 'day')).toBe('2026-03-01');
      expect(periodEnd('nope', 'day')).toBeNull();
    });
    it('has no link for a running total, another time zone, or no period', () => {
      expect(
        listLink('orbit', defaultState, 'created', null, per('2026-11-02', 'week', { cumulative: true })),
      ).toBeNull();
      expect(
        listLink(
          'orbit',
          defaultState,
          'created',
          null,
          per('2026-11-02', 'week', { timeZone: 'Europe/London' }),
        ),
      ).toBeNull();
      expect(listLink('orbit', defaultState, 'created', null)).toBeNull();
      expect(listLink('orbit', defaultState, 'created', null, per('x', 'week'))).toBeNull();
    });
    it('adds the page filters next to the range', () => {
      const out = f(
        listLink(
          'orbit',
          { ...defaultState, stateType: ['completed'] },
          'completed',
          null,
          per('2026-11-02', 'day'),
        ),
      );
      expect(out.and).toHaveLength(3);
      expect(out.and[0]).toEqual({ field: 'stateType', op: 'in', value: ['completed'] });
    });
  });
  it('keeps only completed issues in a link when the segment is the completion period', () => {
    const f = (url: string | null) => JSON.parse(new URL(url!, 'http://x').searchParams.get('f')!);
    expect(f(listLink('orbit', { ...defaultState, segment: 'completed' }, 'stateType', 'started'))).toEqual({
      and: [
        { field: 'completedAt', op: 'set' },
        { field: 'stateType', op: 'in', value: ['started'] },
      ],
    });
  });
  it('knows whether a stored query holds only filters the page state reads', () => {
    expect(
      queryFullyRead(
        new URLSearchParams(
          'measure=count&slice=assignee&team=ORB&stateType=completed&createdFrom=2026-11-01',
        ),
      ),
    ).toBe(true);
    for (const k of [
      'assignee=ann',
      'createdBy=ann',
      'cycle=3',
      'archived=true',
      'state=Todo',
      'query=x',
      'filter=%7B%7D',
    ]) {
      expect(queryFullyRead(new URLSearchParams(`team=ORB&${k}`))).toBe(false);
    }
  });
  it('has no link for a slice the list cannot filter by, or a group with no value', () => {
    expect(listLink('orbit', s, 'milestone', 'x')).toBeNull();
    expect(listLink('orbit', s, 'label', null)).toBeNull();
  });
});

describe('chart maths', () => {
  it('picks whole-number ticks', () => {
    expect(ticks(7)).toEqual([0, 2, 4, 6, 8]);
    expect(ticks(0.2)).toEqual([0, 1]);
  });
  it('picks the axis unit', () => {
    expect(axisUnit(30).name).toBe('min');
    expect(axisUnit(7200).name).toBe('h');
    expect(axisUnit(432000).name).toBe('d');
  });
  it('makes a scatter model with the percentile lines', () => {
    const m = scatterModel(data())!;
    expect(m.points).toHaveLength(2);
    expect(m.yMax).toBe(432000);
    expect(m.lines.map((l) => l.name)).toEqual(['p25', 'p50', 'p75', 'p95']);
    expect(scatterModel(data({ points: [] }))).toBeNull();
  });
});

// LAUN-426: the keyboard model of the scatterplot.
describe('scatter keyboard', () => {
  const pt = (id: string, at: string, value: number) => ({
    id,
    identifier: id.toUpperCase(),
    at,
    value,
    slice: null,
    segment: null,
  });
  const m = scatterModel(
    data({
      points: [
        pt('b', '2026-11-05T10:00:00Z', 50),
        pt('a', '2026-11-01T10:00:00Z', 90),
        pt('c', '2026-11-09T10:00:00Z', 10),
        pt('d', '2026-11-09T10:00:00Z', 10), // ties with c in time and value: the id breaks them
      ],
    }),
  )!;

  it('walks the dots in time order with left and right, and stops at the ends', () => {
    expect(scatterNext(m, 'a', 'ArrowRight')).toBe('b');
    expect(scatterNext(m, 'b', 'ArrowRight')).toBe('c');
    expect(scatterNext(m, 'c', 'ArrowRight')).toBe('d');
    expect(scatterNext(m, 'd', 'ArrowRight')).toBe('d');
    expect(scatterNext(m, 'a', 'ArrowLeft')).toBe('a');
    expect(scatterNext(m, 'c', 'ArrowLeft')).toBe('b');
  });
  it('walks by value with up and down: up is the longer', () => {
    // By value: c (10), d (10), b (50), a (90).
    expect(scatterNext(m, 'c', 'ArrowUp')).toBe('d');
    expect(scatterNext(m, 'd', 'ArrowUp')).toBe('b');
    expect(scatterNext(m, 'b', 'ArrowUp')).toBe('a');
    expect(scatterNext(m, 'a', 'ArrowUp')).toBe('a');
    expect(scatterNext(m, 'b', 'ArrowDown')).toBe('d');
  });
  it('jumps with Home and End, and starts at the first dot in time from nothing', () => {
    expect(scatterNext(m, 'b', 'Home')).toBe('a');
    expect(scatterNext(m, 'b', 'End')).toBe('d');
    for (const k of ['ArrowRight', 'ArrowLeft', 'ArrowUp', 'ArrowDown'] as const)
      expect(scatterNext(m, null, k)).toBe('a');
    expect(scatterNext(m, 'gone', 'ArrowRight')).toBe('a');
  });
  it('has nothing to pick with no dots', () => {
    expect(scatterNext({ ...m, points: [] }, null, 'Home')).toBeNull();
  });
});

// LAUN-426: the burn-up view (two cumulative calls joined on the period).
describe('burn-up', () => {
  const periods = (rows: [string, number][]): Insights =>
    ({
      measure: 'count',
      unit: 'issues',
      slice: 'created',
      segment: 'none',
      bucket: 'week',
      cumulative: true,
      timeZone: 'UTC',
      rows: 0,
      total: st(),
      slices: rows.map(([key, sum]) => ({
        key,
        label: key,
        color: null,
        ref: null,
        stats: st({ count: sum, sum }),
        segments: [],
      })),
      segments: [],
      points: [],
      capped: [],
    }) as Insights;

  it('asks for scope (created) and done (completed), both cumulative, with the same filters', () => {
    const { scope, done } = burnupQueries({
      ...defaultState,
      burnup: true,
      bucket: 'month',
      team: 'ORB',
      slice: 'team',
      segment: 'state',
    });
    expect(scope).toMatchObject({
      measure: 'count',
      slice: 'created',
      cumulative: true,
      bucket: 'month',
      team: 'ORB',
    });
    expect(done).toMatchObject({ slice: 'completed', cumulative: true, bucket: 'month', team: 'ORB' });
    for (const q of [scope, done]) {
      expect(q).not.toHaveProperty('segment');
      expect(q).not.toHaveProperty('burnup');
    }
  });

  it('leaves out the completed dates and the status type, which would cut the scope line', () => {
    const { scope, done } = burnupQueries({
      ...defaultState,
      burnup: true,
      stateType: ['started'],
      completedFrom: '2026-11-01',
      completedTo: '2026-12-01',
      createdFrom: '2026-10-01',
    });
    for (const q of [scope, done]) {
      expect(q).not.toHaveProperty('stateType');
      expect(q).not.toHaveProperty('completedFrom');
      expect(q).not.toHaveProperty('completedTo');
      expect(q).toMatchObject({ createdFrom: '2026-10-01' });
    }
  });

  it('keeps the period in the URL in the burn-up view, where the slice is not a period', () => {
    const on = { ...defaultState, burnup: true, bucket: 'month' as const };
    expect(writeState(on).get('bucket')).toBe('month');
    expect(parseState(writeState(on)).bucket).toBe('month');
    expect(burnupQueries(on).scope.bucket).toBe('month');
  });

  it('drops the periods before the first period of a cut answer, so no line is joined to a false 0', () => {
    const cut = {
      ...periods([
        ['2026-11-09', 8],
        ['2026-11-16', 9],
      ]),
      capped: ['slices' as const],
    };
    const whole = periods([
      ['2026-11-02', 2],
      ['2026-11-09', 3],
      ['2026-11-16', 4],
    ]);
    expect(burnupSeries(cut, whole).map((p) => [p.key, p.scope, p.done])).toEqual([
      ['2026-11-09', 8, 3],
      ['2026-11-16', 9, 4],
    ]);
    expect(burnupSeries(whole, cut).map((p) => p.key)).toEqual(['2026-11-09', '2026-11-16']);
  });

  it('keeps the value of an uncut line that ended before the cut', () => {
    // Done ended in October and nothing was completed since; scope was cut to its latest periods.
    const cut = {
      ...periods([
        ['2026-11-09', 20],
        ['2026-11-16', 21],
      ]),
      capped: ['slices' as const],
    };
    const ended = periods([
      ['2026-10-05', 3],
      ['2026-10-12', 7],
    ]);
    expect(burnupSeries(cut, ended).map((p) => [p.key, p.scope, p.done])).toEqual([
      ['2026-11-09', 20, 7],
      ['2026-11-16', 21, 7],
    ]);
  });

  it('keeps burnup in the URL for count and effort only, and out of the plain API query', () => {
    const on = { ...defaultState, burnup: true };
    expect(writeState(on).get('burnup')).toBe('true');
    expect(parseState(writeState(on)).burnup).toBe(true);
    expect(parseState(new URLSearchParams('burnup=true&measure=leadTime')).burnup).toBe(false);
    expect(writeState({ ...on, measure: 'leadTime' }).has('burnup')).toBe(false);
    expect(toApiQuery(on)).not.toHaveProperty('burnup');
  });

  it('joins the lines on the period: a missing period keeps the last value, and is 0 before the first', () => {
    const scope = periods([
      ['2026-11-02', 5],
      ['2026-11-09', 8],
      ['2026-11-23', 9],
    ]);
    const done = periods([
      ['2026-11-09', 2],
      ['2026-11-16', 4],
    ]);
    expect(burnupSeries(scope, done).map((p) => [p.key, p.scope, p.done])).toEqual([
      ['2026-11-02', 5, 0],
      ['2026-11-09', 8, 2],
      ['2026-11-16', 8, 4],
      ['2026-11-23', 9, 4],
    ]);
    expect(burnupSeries(periods([]), periods([]))).toEqual([]);
  });
});
