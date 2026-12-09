import { screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import { baseRoutes, mockApi } from '../../test/mockApi';
import { renderApp } from '../../test/render';

// LAUN-398: the releases page of one team.
const S1 = '0190f5f0-0000-7000-8000-0000000000a1';
const S2 = '0190f5f0-0000-7000-8000-0000000000a2';
const pipeline = {
  teamId: 't1',
  stages: [
    { id: S1, name: 'Staging', targetStateId: null, problem: null },
    { id: S2, name: 'Production', targetStateId: null, problem: null },
  ],
};
const rel = (id: string, version: string, stageId: string) => ({
  id,
  teamId: 't1',
  stageId,
  name: `Release ${version}`,
  version,
  createdBy: null,
  createdAt: '2026-12-01T00:00:00Z',
  updatedAt: '2026-12-01T00:00:00Z',
  issueCount: 1,
});
const detail = (r: ReturnType<typeof rel>) => ({
  ...r,
  issues: [
    {
      id: 'i1',
      identifier: 'ORB-1',
      title: 'Ship it',
      stateId: 's',
      stateName: 'Done',
      stateType: 'completed',
      archived: false,
    },
  ],
  notes: '# Release\n- ORB-1 Ship it',
});

describe('team releases', () => {
  it('shows a column per stage, reads the next page with the cursor, and opens a release', async () => {
    const cursors: (string | null)[] = [];
    const r1 = rel('r1', '1.0.0', S1);
    const r2 = rel('r2', '0.9.0', S2);
    mockApi({
      ...baseRoutes(),
      'GET /api/v1/orgs/:org/teams/:team/release-pipeline': () => ({ json: pipeline }),
      'GET /api/v1/orgs/:org/teams/:team/releases': (r) => {
        const c = r.url.searchParams.get('cursor');
        cursors.push(c);
        return { json: c ? { items: [r2], nextCursor: null } : { items: [r1], nextCursor: 'next' } };
      },
      'GET /api/v1/orgs/:org/teams/:team/releases/:release': () => ({ json: detail(r1) }),
    });
    const user = userEvent.setup();
    renderApp('/orbit/team/ORB/releases');
    const staging = await screen.findByRole('listitem', { name: 'Stage Staging' });
    expect(within(staging).getByText('Release 1.0.0')).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'Load more' }));
    const prod = await screen.findByRole('listitem', { name: 'Stage Production' });
    expect(await within(prod).findByText('Release 0.9.0')).toBeInTheDocument();
    expect(cursors).toEqual([null, 'next']);
    await user.click(screen.getByRole('button', { name: 'Open release 1.0.0' }));
    expect(await screen.findByLabelText('Linked issues')).toHaveTextContent('Ship it');
    expect(screen.getByLabelText('Release notes')).toHaveTextContent('ORB-1 Ship it');
  });

  it('makes a release, moves its stage and links issues', async () => {
    const r1 = rel('r1', '1.0.0', S1);
    let created: unknown;
    let patched: unknown;
    let linked: unknown;
    mockApi({
      ...baseRoutes(),
      'GET /api/v1/orgs/:org/teams/:team/release-pipeline': () => ({ json: pipeline }),
      'GET /api/v1/orgs/:org/teams/:team/releases': () => ({ json: { items: [r1], nextCursor: null } }),
      'GET /api/v1/orgs/:org/teams/:team/releases/:release': () => ({ json: detail(r1) }),
      'POST /api/v1/orgs/:org/teams/:team/releases': (r) => {
        created = r.body;
        return { status: 201, json: rel('r3', '2.0.0', S1) };
      },
      'PATCH /api/v1/orgs/:org/teams/:team/releases/:release': (r) => {
        patched = r.body;
        return { json: detail(r1) };
      },
      'POST /api/v1/orgs/:org/teams/:team/releases/:release/issues': (r) => {
        linked = r.body;
        return { json: detail(r1) };
      },
    });
    const user = userEvent.setup();
    renderApp('/orbit/team/ORB/releases?release=r1');
    await screen.findByLabelText('Linked issues');
    await user.selectOptions(screen.getByLabelText('Stage'), S2);
    await screen.findByLabelText('Linked issues');
    expect(patched).toEqual({ stageId: S2 });
    await user.type(screen.getByLabelText('Issue identifiers'), 'orb-2, ORB-3');
    await user.click(screen.getByRole('button', { name: 'Link issues' }));
    await screen.findByLabelText('Linked issues');
    expect(linked).toEqual({ issues: ['ORB-2', 'ORB-3'] });
    await user.type(screen.getByLabelText('Release name'), 'Big one');
    await user.type(screen.getByLabelText('Release version'), '2.0.0');
    await user.click(screen.getByRole('button', { name: 'New release' }));
    await screen.findByLabelText('Linked issues');
    expect(created).toEqual({ name: 'Big one', version: '2.0.0' });
  });

  it('unlinks an issue', async () => {
    const r1 = rel('r1', '1.0.0', S1);
    let unlinked = '';
    mockApi({
      ...baseRoutes(),
      'GET /api/v1/orgs/:org/teams/:team/release-pipeline': () => ({ json: pipeline }),
      'GET /api/v1/orgs/:org/teams/:team/releases': () => ({ json: { items: [r1], nextCursor: null } }),
      'GET /api/v1/orgs/:org/teams/:team/releases/:release': () => ({ json: detail(r1) }),
      'DELETE /api/v1/orgs/:org/teams/:team/releases/:release/issues/:issue': (r) => {
        unlinked = r.params.issue!;
        return { status: 204 };
      },
    });
    const user = userEvent.setup();
    renderApp('/orbit/team/ORB/releases?release=r1');
    await user.click(await screen.findByRole('button', { name: 'Unlink ORB-1' }));
    await vi.waitFor(() => expect(unlinked).toBe('ORB-1'));
  });

  it('says why a write failed: 403 needs write access, 409 is a version clash', async () => {
    const r1 = rel('r1', '1.0.0', S1);
    mockApi({
      ...baseRoutes(),
      'GET /api/v1/orgs/:org/teams/:team/release-pipeline': () => ({ json: pipeline }),
      'GET /api/v1/orgs/:org/teams/:team/releases': () => ({ json: { items: [r1], nextCursor: null } }),
      'GET /api/v1/orgs/:org/teams/:team/releases/:release': () => ({ json: detail(r1) }),
      'PATCH /api/v1/orgs/:org/teams/:team/releases/:release': () => ({
        status: 403,
        json: { error: 'write scope required', code: 'insufficient_scope' },
      }),
      'POST /api/v1/orgs/:org/teams/:team/releases': () => ({
        status: 409,
        json: { error: 'version exists', code: 'conflict' },
      }),
    });
    const user = userEvent.setup();
    renderApp('/orbit/team/ORB/releases?release=r1');
    await screen.findByLabelText('Linked issues');
    await user.selectOptions(screen.getByLabelText('Stage'), S2);
    expect(await screen.findByText(/Write access is needed to change releases/)).toBeInTheDocument();
    await user.type(screen.getByLabelText('Release name'), 'Dup');
    await user.type(screen.getByLabelText('Release version'), '1.0.0');
    await user.click(screen.getByRole('button', { name: 'New release' }));
    expect(await screen.findByText(/that version already exists/)).toBeInTheDocument();
  });

  it('says so when the team has no pipeline or is unknown', async () => {
    mockApi({
      ...baseRoutes(),
      'GET /api/v1/orgs/:org/teams/:team/release-pipeline': () => ({ json: { teamId: 't1', stages: [] } }),
      'GET /api/v1/orgs/:org/teams/:team/releases': () => ({ json: { items: [], nextCursor: null } }),
    });
    renderApp('/orbit/team/ORB/releases');
    expect(await screen.findByText('No release pipeline')).toBeInTheDocument();
    mockApi({ ...baseRoutes() });
    renderApp('/orbit/team/ZZZ/releases');
    expect(await screen.findByText('Team not found')).toBeInTheDocument();
  });
});
