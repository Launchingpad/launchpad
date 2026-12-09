import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { baseRoutes, makeIssue, mockApi } from '../../test/mockApi';
import { renderApp } from '../../test/render';

// LAUN-389: the delegate is a row and card property, off by default (decisions-T104 #14).

const delegate = { id: 'a1', username: 'bot', name: 'Build Bot' };

beforeEach(() => {
  localStorage.clear();
  document.cookie = 'odt_csrf=csrf-test; path=/';
  mockApi({
    ...baseRoutes(),
    'GET /api/v1/orgs/:org/issues': () => ({
      json: { items: [makeIssue(1, { title: 'Delegated', delegate })], nextCursor: null },
    }),
  });
});
afterEach(() => vi.restoreAllMocks());

describe.each([
  ['list row', '/orbit/issues'],
  ['board card', '/orbit/issues?view=board'],
])('%s', (_name, path) => {
  it('shows the delegate only after the Delegate property is ticked', async () => {
    const user = userEvent.setup();
    renderApp(path);
    await screen.findByText('Delegated');
    expect(screen.queryByTitle('Delegate: Build Bot')).toBeNull();
    await user.click(await screen.findByRole('button', { name: /^Display/ }));
    const panel = screen.getByRole('group', { name: 'Display options' });
    await user.click(within(panel).getByRole('checkbox', { name: 'Delegate' }));
    await waitFor(() => expect(screen.getAllByTitle('Delegate: Build Bot').length).toBeGreaterThan(0));
  });
});
