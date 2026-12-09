import { screen, within } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import type { Cycle } from '../../api/types';
import { joinServer, page } from '../../test/join';
import { team } from '../../test/mockApi';
import { renderApp } from '../../test/render';

// LAUN-307: the cycles list shows the verdict of the running cycle and the success score of a past one.
const day = 86400_000;
const iso = (d: number) => new Date(Date.now() + d * day).toISOString();
const today = new Intl.DateTimeFormat('en-CA', { timeZone: 'Europe/London' }).format(new Date());
const cy = (n: number, from: number, to: number, over: Partial<Cycle> = {}): Cycle => ({
  id: `cy${n}`,
  team: { id: 'team1', key: 'ORB', name: 'Orbit' },
  number: n,
  name: null,
  description: '',
  startsAt: iso(from),
  endsAt: iso(to),
  completedAt: null,
  createdAt: iso(from),
  updatedAt: iso(from),
  archivedAt: null,
  ...over,
});
const snap = (date: string, scope: number, done: number, started: number) => ({
  cycleId: 'x',
  date,
  scopeCount: scope,
  triageCount: 0,
  backlogCount: 0,
  unstartedCount: 0,
  startedCount: started,
  completedCount: done,
  canceledCount: 0,
  scopePoints: 0,
  startedPoints: 0,
  completedPoints: 0,
  updatedAt: iso(0),
});

describe('cycles list graph signals', () => {
  it('shows On track for the running cycle and Success for a past one', async () => {
    joinServer({
      routes: {
        'GET /api/v1/orgs/:org/teams': () => ({ json: page([{ ...team, cyclesEnabled: true }]) }),
        'GET /api/v1/orgs/:org/cycles': () => ({
          json: {
            items: [cy(3, -2, 12), cy(2, -16, -2, { completedAt: iso(-2) })],
            nextCursor: null,
          },
        }),
        'GET /api/v1/orgs/:org/cycles/:cycle/snapshots': (r) => ({
          json: page([r.params.cycle === 'cy3' ? snap(today, 10, 10, 0) : snap(today, 10, 5, 4)]),
        }),
      },
    });
    renderApp('/orbit/team/ORB/cycles');
    const current = await screen.findByRole('region', { name: 'Current' });
    const v = await within(current).findByText('On track');
    expect(v).toHaveAttribute('title', expect.stringContaining('at the start of today'));
    const past = screen.getByRole('region', { name: 'Past' });
    const s = await within(past).findByTestId('cycle-success');
    expect(s).toHaveTextContent('Success 60%');
    expect(s).toHaveAttribute('title', expect.stringContaining('0.25'));
    expect(within(past).queryByText('On track')).toBeNull();
  });
});
