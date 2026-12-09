import { screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it } from 'vitest';
import { joinServer, page } from '../../test/join';
import { projectOf } from '../../test/mockApi';
import { renderApp } from '../../test/render';
import { graphRange, predictionText, targetGap, xFrac, yTop } from './graphModel';

const ID = '01a00000-0000-7000-8000-000000000001';

const pt = (date: string, scope: number, started: number, done: number, drop = 0) => ({
  date,
  scopePoints: scope,
  startedPoints: started,
  completedPoints: done,
  scopeCount: scope,
  startedCount: started,
  completedCount: done,
  scopeDrop: drop,
});

const graph = {
  projectId: ID,
  startDate: null,
  targetDate: '2026-12-01',
  points: [pt('2026-11-02', 10, 0, 0), pt('2026-11-09', 12, 3, 4), pt('2026-11-10', 8, 3, 4, 4)],
  weeks: [
    { weekStart: '2026-11-02', completedPoints: 4 },
    { weekStart: '2026-11-09', completedPoints: 0 },
  ],
  breakdown: {
    assignees: [
      { id: 'u1', name: 'Chen', username: 'chen', color: null, scope: 5, completed: 2, percent: 40 },
      { id: null, name: 'Unassigned', username: null, color: null, scope: 3, completed: 2, percent: 66 },
    ],
    labels: [{ id: 'l1', name: 'Bug', username: null, color: '#f00', scope: 4, completed: 1, percent: 25 }],
  },
  prediction: {
    status: 'ready',
    velocity: 2.5,
    remainingPoints: 4.25,
    optimistic: '2026-11-24',
    expected: '2026-12-01',
    pessimistic: '2026-12-10',
  },
};

describe('graph model', () => {
  it('widens the range to a later target date', () => {
    const r = graphRange(graph)!;
    expect(xFrac(r, '2026-11-02')).toBe(0);
    expect(xFrac(r, '2026-12-01')).toBe(1);
    expect(graphRange({ points: [], targetDate: null })).toBeNull();
  });
  it('rounds the y top up', () => {
    expect(yTop(graph)).toBe(20);
  });
  it('words every prediction status', () => {
    expect(predictionText(graph.prediction as never)).toContain('2026-12-01');
    expect(predictionText({ ...graph.prediction, status: 'not_enough_data' } as never)).toContain('one week');
    expect(predictionText({ ...graph.prediction, status: 'no_velocity' } as never)).toContain(
      'no finish date',
    );
    expect(predictionText({ ...graph.prediction, status: 'complete' } as never)).toContain('done');
  });
});

describe('graph model, target date', () => {
  it('widens the range when the target is before the first point', () => {
    const r = graphRange({ points: graph.points, targetDate: '2026-10-20' })!;
    expect(xFrac(r, '2026-10-20')).toBe(0);
    expect(xFrac(r, '2026-11-02')).toBeGreaterThan(0);
    expect(xFrac(r, '2026-11-10')).toBe(1);
  });
  it('says days late or early against the target, also for a past target', () => {
    expect(targetGap('2026-12-05', '2026-12-01')).toContain('4 days late');
    expect(targetGap('2026-11-29', '2026-12-01')).toContain('2 days early');
    expect(targetGap('2026-12-02', '2026-12-01')).toContain('1 day late');
    expect(targetGap('2026-12-01', '2026-12-01')).toContain('target date');
    expect(targetGap('2026-12-01', null)).toBe('');
    expect(predictionText(graph.prediction as never, '2026-10-01')).toContain('61 days late');
  });
  it('words the inactive status and the unit', () => {
    expect(predictionText({ ...graph.prediction, status: 'inactive' } as never)).toContain('archived');
    expect(predictionText(graph.prediction as never)).toContain('points a week');
  });
});

describe('Project graph section (LAUN-306)', () => {
  const projectRoutes = (noIssues: boolean) => ({
    'GET /api/v1/orgs/:org/projects/:project/customer-requests': () => ({
      json: { items: [], nextCursor: null },
    }), // LAUN-287
    'GET /api/v1/orgs/:org/projects/:project': () => ({
      json: projectOf({
        labels: [],
        id: ID,
        name: 'Alpha',
        description: '',
        content: '',
        contentTruncated: false,
        state: 'started',
        lead: null,
        startDate: null,
        targetDate: null,
        teams: [{ id: 'team1', key: 'ORB', name: 'Orbit' }],
        version: 1,
        createdAt: '2026-10-01T00:00:00Z',
        updatedAt: '2026-10-01T00:00:00Z',
        startedAt: null,
        completedAt: null,
        canceledAt: null,
        archivedAt: null,
        updateSchedule: { frequency: 'none', weekday: 5, hour: 9 },
        avatarUrl: null,
        emoji: null,
        issueCounts: { total: noIssues ? 0 : 3, scope: 0, done: 0, started: 0, canceled: 0 },
      }),
    }),
    'GET /api/v1/orgs/:org/milestones': () => ({ json: page([]) }),
    'GET /api/v1/orgs/:org/issues': () => ({ json: page([]) }),
    'GET /api/v1/orgs/:org/projects/:project/updates': () => ({ json: page([]) }),
    'GET /api/v1/orgs/:org/projects/:project/dependencies': () => ({ json: { blocks: [], blockedBy: [] } }),
    'GET /api/v1/orgs/:org/projects/:project/resources': () => ({ json: { items: [], nextCursor: null } }),
    'GET /api/v1/orgs/:org/projects/:project/members': () => ({ json: { items: [] } }),
  });
  it('asks for issues when the project has none', async () => {
    joinServer({
      routes: {
        ...projectRoutes(true),
        'GET /api/v1/orgs/:org/projects/:project/graph': () => ({
          json: { ...graph, points: [], weeks: [] },
        }),
      },
    });
    renderApp(`/orbit/projects/${ID}`);
    expect(await screen.findByText('Add issues to start the graph.')).toBeInTheDocument();
  });
  it('needs two days with one point', async () => {
    joinServer({
      routes: {
        ...projectRoutes(false),
        'GET /api/v1/orgs/:org/projects/:project/graph': () => ({
          json: { ...graph, points: [graph.points[0]], weeks: [] },
        }),
      },
    });
    renderApp(`/orbit/projects/${ID}`);
    expect(await screen.findByText('The graph needs at least two days.')).toBeInTheDocument();
  });
  it('shows an error with a retry when the read fails', async () => {
    let n = 0;
    joinServer({
      routes: {
        ...projectRoutes(false),
        'GET /api/v1/orgs/:org/projects/:project/graph': () =>
          ++n === 1 ? { status: 500, json: { error: 'boom', code: 'internal' } } : { json: graph },
      },
    });
    renderApp(`/orbit/projects/${ID}`);
    expect(await screen.findByText('Could not load the graph')).toBeInTheDocument();
    await userEvent.click(screen.getByRole('button', { name: 'Try again' }));
    expect(await screen.findByRole('img', { name: /Project graph/ })).toBeInTheDocument();
  });
  it('has a table for screen readers', async () => {
    joinServer({
      routes: {
        ...projectRoutes(false),
        'GET /api/v1/orgs/:org/projects/:project/graph': () => ({ json: graph }),
      },
    });
    renderApp(`/orbit/projects/${ID}`);
    const table = await screen.findByRole('table', { name: /Project graph data/ });
    expect(table).toBeInTheDocument();
  });
  it('shows the chart, the target line, the breakdown with filter links and the prediction', async () => {
    joinServer({
      routes: {
        'GET /api/v1/orgs/:org/projects/:project': () => ({
          json: projectOf({
            labels: [],
            id: ID,
            name: 'Alpha',
            description: '',
            content: '',
            contentTruncated: false,
            state: 'started',
            lead: null,
            startDate: null,
            targetDate: null,
            teams: [{ id: 'team1', key: 'ORB', name: 'Orbit' }],
            version: 1,
            createdAt: '2026-10-01T00:00:00Z',
            updatedAt: '2026-10-01T00:00:00Z',
            startedAt: null,
            completedAt: null,
            canceledAt: null,
            archivedAt: null,
            updateSchedule: { frequency: 'none', weekday: 5, hour: 9 },
            avatarUrl: null,
            emoji: null,
            issueCounts: { total: 3, scope: 0, done: 0, started: 0, canceled: 0 },
          }),
        }),
        'GET /api/v1/orgs/:org/projects/:project/graph': () => ({ json: graph }),
        'GET /api/v1/orgs/:org/milestones': () => ({ json: page([]) }),
        'GET /api/v1/orgs/:org/issues': () => ({ json: page([]) }),
        'GET /api/v1/orgs/:org/projects/:project/updates': () => ({ json: page([]) }),
      },
    });
    renderApp(`/orbit/projects/${ID}`);
    expect(await screen.findByRole('heading', { name: 'Graph' })).toBeInTheDocument();
    expect(screen.getByRole('img', { name: /Project graph/ })).toBeInTheDocument();
    expect(screen.getByTestId('target-line')).toBeInTheDocument();
    expect(screen.getByText(/Expected finish 2026-12-01/)).toBeInTheDocument();
    const links = screen.getAllByRole('link', { name: 'Filter' });
    expect(links.map((l) => l.getAttribute('href'))).toEqual([
      `/orbit/projects/${ID}?assignee=chen`,
      `/orbit/projects/${ID}?label=Bug`,
    ]);
    expect(screen.getByText('66%')).toBeInTheDocument();
  });
});
