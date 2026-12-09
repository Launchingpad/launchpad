import { render, screen, within } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { BurnUp } from './BurnUp';
import { burnModel } from './burnModel';
import { seriesOf, successScore, targetLine, usesPoints, verdict } from './cycleGraph';
import type { CycleSnapshot } from './queries';

// 2026-10-12 is a Monday. Every time is fixed; nothing reads the real clock.
const mon = Date.UTC(2026, 9, 12);
const DAY = 86400_000;
const week = (n: number, from = mon) => Array.from({ length: n }, (_, i) => from + i * DAY);
const flat = (n: number, scope: number) => new Array<number | null>(n).fill(scope);

const row = (date: string, o: Partial<CycleSnapshot> = {}): CycleSnapshot => ({
  cycleId: 'c',
  date,
  scopeCount: 10,
  triageCount: 0,
  backlogCount: 0,
  unstartedCount: 1,
  startedCount: 4,
  completedCount: 5,
  canceledCount: 0,
  scopePoints: 0,
  startedPoints: 0,
  completedPoints: 0,
  updatedAt: '2026-10-14T00:00:00Z',
  ...o,
});

describe('successScore', () => {
  it('counts done 100 percent and started 25 percent', () => {
    expect(successScore({ scope: 10, done: 5, started: 4 })).toBe(60);
  });
  it('has no score without scope', () => {
    expect(successScore({ scope: 0, done: 0, started: 0 })).toBeNull();
  });
});

describe('targetLine', () => {
  it('never exceeds the scope of a day, even on a weekend after a scope cut', () => {
    // Fri scope 10 -> target 8 at most; Sat scope falls to 3: the flat day must not stay at the old target.
    const t = targetLine(week(3, Date.UTC(2026, 9, 16)), [10, 3, 3]);
    expect(t.every((v, i) => v <= [10, 3, 3][i]!)).toBe(true);
  });
  it('is flat on Saturday and Sunday', () => {
    expect(targetLine(week(7), flat(7, 10))).toEqual([2, 4, 6, 8, 10, 10, 10]);
  });
  it('follows the weekend of the team (LAUN-363)', () => {
    // Friday and Saturday off: Monday to Thursday are the working days, Sunday works too.
    expect(targetLine(week(7), flat(7, 10), [5, 6])).toEqual([2, 4, 6, 8, 8, 8, 10]);
    // No weekend: every day works.
    expect(targetLine(week(5), flat(5, 10), [])).toEqual([2, 4, 6, 8, 10]);
  });
  it('spreads over every day when no day is a working day', () => {
    expect(targetLine([mon + 5 * DAY, mon + 6 * DAY], flat(2, 10))).toEqual([5, 10]);
  });
  it('a 3-day cycle Friday to Sunday has one working day', () => {
    expect(targetLine(week(3, mon + 4 * DAY), flat(3, 9))).toEqual([9, 9, 9]);
  });
  it('keeps its past slope when the scope grows, and steepens after', () => {
    // Scope 10 on Monday and Tuesday, 20 from Wednesday.
    const t = targetLine(week(5), [10, null, 20, null, null]);
    expect(t.slice(0, 2)).toEqual([2, 4]); // unchanged by the later growth
    expect(t[2]).toBeCloseTo(4 + 16 / 3);
    expect(t[4]).toBeCloseTo(20);
  });
});

describe('verdict', () => {
  it('is on track at or above the target and behind below it', () => {
    expect(verdict(4, 4, 10)).toBe('on-track');
    expect(verdict(5, 4, 10)).toBe('on-track');
    expect(verdict(3, 4, 10)).toBe('behind');
    expect(verdict(0, 0, 0)).toBeNull();
  });
});

describe('points or issues', () => {
  const pts = row('2026-10-14', { scopePoints: 20, startedPoints: 6, completedPoints: 8 });
  it('uses points when the setting is points and the cycle has estimates', () => {
    expect(usesPoints([pts], 'points')).toBe(true);
    expect(seriesOf(pts, true)).toEqual({ unit: 'points', scope: 20, started: 6, done: 8 });
  });
  it('falls back to issues with no estimates, and stays in issues by setting', () => {
    expect(usesPoints([row('2026-10-14')], 'points')).toBe(false);
    expect(usesPoints([pts], 'issues')).toBe(false);
    expect(seriesOf(pts, false).scope).toBe(10);
  });
});

const cycle = { startsAt: '2026-10-12T00:00:00Z', endsAt: '2026-10-19T00:00:00Z' };
const WED = Date.parse('2026-10-14T10:00:00Z');

describe('burnModel with a target', () => {
  it('compares with the target at the start of today and keeps the past slope', () => {
    const m = burnModel(cycle, [row('2026-10-14')], 'UTC', WED)!;
    expect(m.days.map((d) => d.target)).toEqual([2, 4, 6, 8, 10, 10, 10]);
    expect(m.days[2]!.top).toBe(9);
    expect(m.verdictTarget).toBe(4); // the end of Tuesday
    expect(m.verdict).toBe('on-track'); // 5 done at or above 4
    expect(m.unit).toBe('issues');
  });
  it('is behind below the start-of-day target', () => {
    const m = burnModel(cycle, [row('2026-10-14', { completedCount: 3 })], 'UTC', WED)!;
    expect(m.verdict).toBe('behind');
  });
  it('has no verdict for a past or completed cycle, but still has the target', () => {
    const m = burnModel(cycle, [row('2026-10-14')], 'UTC', WED, 'issues', true)!;
    expect(m.verdict).toBeNull();
    expect(m.hasTarget).toBe(true);
    const later = burnModel(cycle, [row('2026-10-14')], 'UTC', Date.parse('2026-11-01T00:00:00Z'))!;
    expect(later.verdict).toBeNull();
    expect(later.hasTarget).toBe(true);
  });
  it('follows the team weekend (Friday and Saturday)', () => {
    const m = burnModel(cycle, [row('2026-10-14')], 'UTC', WED, 'issues', false, [5, 6])!;
    expect(m.days.map((d) => d.target)).toEqual([2, 4, 6, 8, 8, 8, 10]);
  });
  it('has no target without scope', () => {
    const m = burnModel(cycle, [row('2026-10-14', { scopeCount: 0 })], 'UTC', WED)!;
    expect(m.hasTarget).toBe(false);
    expect(m.verdict).toBeNull();
  });
  it('finds today in the team zone near a day boundary', () => {
    // 01:00 on Wednesday 14 Oct in Auckland (+13) is still Tuesday in UTC.
    const nz = { startsAt: '2026-10-11T11:00:00Z', endsAt: '2026-10-18T11:00:00Z' };
    const m = burnModel(nz, [row('2026-10-14')], 'Pacific/Auckland', Date.parse('2026-10-13T12:00:00Z'))!;
    expect(m.today).toBe(2);
    expect(m.days[0]!.time).toBe(mon);
  });
  it('handles a cycle of 2 days (a weekend) and 3 days', () => {
    const sat = { startsAt: '2026-10-17T00:00:00Z', endsAt: '2026-10-19T00:00:00Z' };
    expect(
      burnModel(sat, [row('2026-10-17')], 'UTC', Date.parse('2026-10-17T10:00:00Z'))!.days.map(
        (d) => d.target,
      ),
    ).toEqual([5, 10]);
    const fri = { startsAt: '2026-10-16T00:00:00Z', endsAt: '2026-10-19T00:00:00Z' };
    const m = burnModel(fri, [row('2026-10-16')], 'UTC', Date.parse('2026-10-17T10:00:00Z'))!;
    expect(m.days.map((d) => d.target)).toEqual([10, 10, 10]);
    expect(m.verdict).toBe('behind'); // 5 done, Friday's end target 10
  });
});

describe('BurnUp graph', () => {
  const pts = row('2026-10-14', { scopePoints: 20, startedPoints: 6, completedPoints: 14 });
  it('says the verdict in words, with a tooltip, and names the unit', () => {
    render(<BurnUp cycle={cycle} rows={[pts]} zone="UTC" now={WED} measure="points" />);
    const v = screen.getByText('On track'); // 14 of 20, start-of-day target 8
    expect(v).toHaveAttribute('title', expect.stringContaining('target of 8 at the start of today'));
    expect(screen.getByTestId('burn-unit')).toHaveTextContent('in points');
    const table = screen.getByRole('table', { name: 'Burn-up by day, in points' });
    expect(within(table).getByRole('columnheader', { name: 'Target' })).toBeInTheDocument();
    expect(within(table).getByRole('row', { name: '14 Oct 20 14 6 12' })).toBeInTheDocument();
  });
  it('says when points fell back to issues', () => {
    render(<BurnUp cycle={cycle} rows={[row('2026-10-14')]} zone="UTC" now={WED} measure="points" />);
    expect(screen.getByTestId('burn-unit')).toHaveTextContent('in issues (no estimates in this cycle)');
  });
  it('draws the target line on a past cycle, with no verdict', () => {
    const { container } = render(
      <BurnUp cycle={cycle} rows={[row('2026-10-18')]} zone="UTC" now={WED} past />,
    );
    expect(container.querySelectorAll('path')).toHaveLength(4);
    expect(screen.queryByText('On track')).toBeNull();
    expect(screen.queryByText('Behind')).toBeNull();
  });
  it('shows the success score with its formula on a past cycle only', () => {
    const { rerender } = render(
      <BurnUp cycle={cycle} rows={[row('2026-10-18')]} zone="UTC" now={WED} past />,
    );
    const s = screen.getByTestId('cycle-success');
    expect(s).toHaveTextContent('Success 60%');
    expect(s).toHaveAttribute('title', expect.stringContaining('(done + 0.25 * started) / scope'));
    rerender(<BurnUp cycle={cycle} rows={[row('2026-10-18')]} zone="UTC" now={WED} />);
    expect(screen.queryByTestId('cycle-success')).toBeNull();
  });
});
