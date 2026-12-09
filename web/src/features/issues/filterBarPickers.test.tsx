import { screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { beforeEach, describe, expect, it } from 'vitest';
import { baseRoutes, mockApi } from '../../test/mockApi';
import { renderApp } from '../../test/render';

// LAUN-361: the Advanced filter builder offers the lists the filter bar loads.

beforeEach(() => {
  document.cookie = 'odt_csrf=csrf-test; path=/';
});

describe('Advanced filter pickers in the filter bar', () => {
  it('lists the org state, label, project, team and member choices', async () => {
    mockApi({
      ...baseRoutes(),
      'GET /api/v1/orgs/:org/projects': () => ({
        json: { items: [{ id: 'p1', name: 'Web rebuild', avatarUrl: null, emoji: null }], nextCursor: null },
      }),
    });
    const user = userEvent.setup();
    renderApp('/orbit/issues');
    await user.click(await screen.findByRole('button', { name: /^Advanced/ }));
    await user.click(screen.getByRole('button', { name: 'Add rule' }));
    const optionsOf = (field: string) =>
      user.selectOptions(screen.getByLabelText('Field 1.1'), field).then(() =>
        within(screen.getByLabelText('Add value 1.1'))
          .getAllByRole('option')
          .map((o) => o.textContent),
      );
    expect(await optionsOf('assignee')).toEqual(expect.arrayContaining(['Me', 'Unassigned', 'Chen']));
    expect(await optionsOf('state')).toContain('Backlog');
    expect(await optionsOf('label')).toContain('bug');
    expect(await optionsOf('team')).toContain('Orbit (ORB)');
    expect(await optionsOf('priority')).toContain('Urgent');
    await expect.poll(() => optionsOf('project')).toContain('Web rebuild');
  });
});
