import { QueryClient } from '@tanstack/react-query';
import { screen } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { invalidateForEvent } from '../../api/events';
import { joinServer, page } from '../../test/join';
import { team } from '../../test/mockApi';
import { renderApp } from '../../test/render';
import { capacityPercent, capacityText } from './capacity';
import type { CycleCapacity } from './queries';

const base: CycleCapacity = {
  cycleId: 'cy4',
  status: 'upcoming',
  unit: 'points',
  planned: 18,
  velocity: 20,
  historyCycles: 3,
  remaining: 2,
  verdict: 'fits',
};

describe('capacityText', () => {
  it('says fits with the numbers', () => {
    expect(capacityText(base)).toBe(
      'Fits: planned 18 of 20 points (average of the last 3 completed cycles); 2 points to spare.',
    );
  });
  it('says over with the excess', () => {
    expect(capacityText({ ...base, planned: 23, remaining: -3, verdict: 'over' })).toContain(
      'Over capacity: planned 23 of 20 points',
    );
    expect(capacityText({ ...base, planned: 23, remaining: -3, verdict: 'over' })).toContain(
      '3 points over.',
    );
  });
  it('says exactly at velocity on the boundary', () => {
    expect(capacityText({ ...base, planned: 20, remaining: 0 })).toContain('exactly at velocity');
  });
  it('uses issues for a team with no estimates and one decimal for an average', () => {
    const t = capacityText({ ...base, unit: 'issues', velocity: 4.5, historyCycles: 2, remaining: 1.5 });
    expect(t).toContain('4.5 issues (average of the last 2 completed cycles)');
  });
  it('says there is no velocity without history', () => {
    expect(
      capacityText({ ...base, velocity: null, remaining: null, historyCycles: 0, verdict: 'unknown' }),
    ).toBe('Planned: 18 points. No completed cycle yet, so no velocity to compare with.');
  });
});

describe('capacityPercent', () => {
  it('is the planned share, capped at 100', () => {
    expect(capacityPercent(base)).toBe(90);
    expect(capacityPercent({ ...base, planned: 50 })).toBe(100);
    expect(capacityPercent({ ...base, velocity: 0, planned: 3 })).toBe(100);
    expect(capacityPercent({ ...base, velocity: null })).toBe(0);
  });
});

describe('capacity bar on the cycle page', () => {
  const day = 86400_000;
  const iso = (d: number) => new Date(Date.now() + d * day).toISOString();
  const cycle = {
    id: 'cy4',
    team: { id: 'team1', key: 'ORB', name: 'Orbit' },
    number: 4,
    name: null,
    description: '',
    startsAt: iso(12),
    endsAt: iso(26),
    completedAt: null,
    createdAt: iso(0),
    updatedAt: iso(0),
    archivedAt: null,
  };
  const routes = (cap: object) => ({
    'GET /api/v1/orgs/:org/teams': () => ({ json: page([{ ...team, cyclesEnabled: true }]) }),
    'GET /api/v1/orgs/:org/cycles': () => ({ json: { items: [cycle], nextCursor: null } }),
    'GET /api/v1/orgs/:org/cycles/:cycle/snapshots': () => ({ json: page([]) }),
    'GET /api/v1/orgs/:org/cycles/:cycle/capacity': () => ({ json: cap }),
  });

  it('shows the sentence and a meter for an upcoming cycle', async () => {
    joinServer({ routes: routes(base) });
    renderApp('/orbit/team/ORB/cycle/4');
    expect(await screen.findByText(/Fits: planned 18 of 20 points/)).toBeInTheDocument();
    expect(screen.getByRole('meter')).toHaveAttribute('aria-valuenow', '90');
  });

  it('shows over capacity in words', async () => {
    joinServer({
      routes: routes({ ...base, planned: 25, remaining: -5, verdict: 'over' }),
    });
    renderApp('/orbit/team/ORB/cycle/4');
    expect(await screen.findByText(/Over capacity: planned 25 of 20 points/)).toBeInTheDocument();
  });
});

describe('capacity cache', () => {
  it.each(['issue.created', 'issue.updated', 'issue.deleted', 'cycle.updated', 'cycle.completed'])(
    '%s refetches the capacity but not the snapshots',
    (type) => {
      const qc = new QueryClient();
      qc.setQueryData(['org', 'orbit', 'cycle-capacity', 'cy4'], base);
      qc.setQueryData(['org', 'orbit', 'cycle-progress', 'cy4'], []);
      invalidateForEvent(qc, 'orbit', { type } as never);
      expect(qc.getQueryState(['org', 'orbit', 'cycle-capacity', 'cy4'])?.isInvalidated).toBe(true);
      // The snapshot call writes a row: only the issue.deleted and cycle events refetch it (LAUN-172, LAUN-201).
      const progress = qc.getQueryState(['org', 'orbit', 'cycle-progress', 'cy4'])?.isInvalidated;
      expect(progress).toBe(type !== 'issue.created' && type !== 'issue.updated');
    },
  );
});
