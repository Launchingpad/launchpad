import { screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it } from 'vitest';
import { baseRoutes, makeIssue, mockApi } from '../../test/mockApi';
import { renderApp } from '../../test/render';

// LAUN-257: the archive page of one team.
describe('team archive', () => {
  const archived = makeIssue(7, { title: 'Old finished work', archivedAt: '2026-10-20T00:00:00Z' });

  it('lists archived issues of the team with the archived filter, and searches by title', async () => {
    const urls: URL[] = [];
    mockApi({
      ...baseRoutes(),
      'GET /api/v1/orgs/:org/issues': (r) => {
        urls.push(r.url);
        const q = r.url.searchParams.get('query');
        return { json: { items: q && !archived.title.includes(q) ? [] : [archived], nextCursor: null } };
      },
    });
    const user = userEvent.setup();
    renderApp('/orbit/team/ORB/archive');
    expect(await screen.findByText('Old finished work')).toBeInTheDocument();
    expect(urls[0]!.searchParams.get('archived')).toBe('true');
    expect(urls[0]!.searchParams.get('team')).toBe('ORB');
    await user.type(screen.getByLabelText('Search archived issues'), 'nothing like it');
    expect(await screen.findByText('No archived issue matches')).toBeInTheDocument();
    expect(urls.at(-1)!.searchParams.get('query')).toBe('nothing like it');
  });

  it('restores an issue', async () => {
    let restored = '';
    mockApi({
      ...baseRoutes(),
      'GET /api/v1/orgs/:org/issues': () => ({ json: { items: [archived], nextCursor: null } }),
      'POST /api/v1/orgs/:org/issues/:issue/unarchive': (r) => {
        restored = r.params.issue!;
        return { json: { ...archived, archivedAt: null } };
      },
    });
    const user = userEvent.setup();
    renderApp('/orbit/team/ORB/archive');
    const row = (await screen.findByText('Old finished work')).closest('li')!;
    await user.click(within(row).getByRole('button', { name: 'Restore ORB-7' }));
    await screen.findByText('Old finished work');
    expect(restored).toBe('ORB-7');
  });

  it('says so when the archive is empty or the team is unknown', async () => {
    mockApi({ ...baseRoutes() });
    renderApp('/orbit/team/ORB/archive');
    expect(await screen.findByText('The archive is empty')).toBeInTheDocument();
    mockApi({ ...baseRoutes() });
    renderApp('/orbit/team/ZZZ/archive');
    expect(await screen.findByText('Team not found')).toBeInTheDocument();
  });
});
