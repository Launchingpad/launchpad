import { screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it } from 'vitest';
import { baseRoutes, mockApi, type Handler } from '../../test/mockApi';
import { renderApp } from '../../test/render';

// LAUN-309: the Reviews page (server rules: decisions-T57).

const item = (over: Record<string, unknown> = {}) => ({
  id: 'r1',
  issueId: 'i1',
  issueIdentifier: 'ORB-7',
  issueTitle: 'Fix the login redirect',
  teamId: 't1',
  teamKey: 'ORB',
  provider: 'github',
  repoPath: 'acme/app',
  number: 17,
  url: 'https://github.com/acme/app/pull/17',
  title: '<b>Fix login</b>',
  author: 'example-dev',
  state: 'open',
  changesRequested: false,
  checks: null,
  updatedAt: '2026-11-18T10:00:00Z',
  ...over,
});

function server(reviews: (q: URLSearchParams) => unknown, routes: Record<string, Handler> = {}) {
  const calls: string[] = [];
  const api = mockApi({
    ...baseRoutes(),
    'GET /api/v1/orgs/:org/me/reviews': (r) => {
      calls.push(r.url.search);
      return { json: reviews(r.url.searchParams) };
    },
    ...routes,
  });
  return { api, calls };
}

describe('Reviews page', () => {
  it('lists a request as plain text with its issue, and asks for role reviewer first', async () => {
    const { calls } = server(() => ({ items: [item()], truncated: false, hasLinkedAccount: true }));
    renderApp('/orbit/reviews');
    expect(await screen.findByText(/#17/)).toBeTruthy();
    // Host text is a text node, never HTML.
    expect(screen.getByText(/<b>Fix login<\/b>/)).toBeTruthy();
    expect(screen.getByRole('link', { name: /ORB-7 Fix the login redirect/ }).getAttribute('href')).toBe(
      '/orbit/issue/ORB-7',
    );
    expect(calls[0]).toContain('role=reviewer');
    expect(calls[0]).toContain('state=opened');
  });

  it('switches to the author tab and keeps it in the address', async () => {
    const { calls } = server((q) => ({
      items:
        q.get('role') === 'author' ? [item({ id: 'r2', changesRequested: true, checks: 'failure' })] : [],
      truncated: false,
      hasLinkedAccount: true,
    }));
    renderApp('/orbit/reviews');
    expect(await screen.findByText('Nothing waits for your review')).toBeTruthy();
    await userEvent.click(screen.getByRole('button', { name: 'Mine to act on', pressed: false }));
    expect(await screen.findByText('Changes requested')).toBeTruthy();
    expect(screen.getByText('Checks failed')).toBeTruthy();
    await waitFor(() => expect(calls.some((c) => c.includes('role=author'))).toBe(true));
    expect(screen.getByRole('button', { name: 'Mine to act on', pressed: true })).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Awaiting my review', pressed: false })).toBeTruthy();
  });

  it('shows the hint to link a git account, and no list, when no handle is linked', async () => {
    server(() => ({ items: [], truncated: false, hasLinkedAccount: false }));
    renderApp('/orbit/reviews');
    expect(await screen.findByText('Link your git account')).toBeTruthy();
    expect(screen.getByRole('link', { name: /Connected accounts/ }).getAttribute('href')).toBe(
      '/orbit/settings/connected-accounts',
    );
  });

  it('sends the state and team filters', async () => {
    const { calls } = server(() => ({ items: [], truncated: false, hasLinkedAccount: true }));
    renderApp('/orbit/reviews?role=author&state=merged&team=ORB');
    await screen.findByText('Nothing needs your action');
    expect(calls[0]).toContain('role=author');
    expect(calls[0]).toContain('state=merged');
    expect(calls[0]).toContain('team=ORB');
  });

  it('is in the sidebar', async () => {
    server(() => ({ items: [], truncated: false, hasLinkedAccount: true }));
    renderApp('/orbit/reviews');
    await screen.findByText('Nothing waits for your review');
    expect(
      screen.getByRole('navigation', { name: 'Primary' }).querySelector('a[href="/orbit/reviews"]'),
    ).toBeTruthy();
  });
});
