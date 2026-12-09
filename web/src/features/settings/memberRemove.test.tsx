import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it } from 'vitest';
import { callsTo, joinServer, page } from '../../test/join';
import { members, team, type Handler } from '../../test/mockApi';
import { renderApp } from '../../test/render';

// LAUN-332 (decisions-T54): an org admin removes a human member on Settings, Members.

const dana = { ...members[1]!, id: 'u3', username: 'dana', name: 'Dana', isAgent: false };

function server(del?: Handler) {
  let list = [...members, dana];
  return joinServer({
    routes: {
      'GET /api/v1/orgs/:org/teams': () => ({ json: page([team]) }),
      'GET /api/v1/orgs/:org/users': () => ({ json: page(list) }),
      'DELETE /api/v1/orgs/:org/users/:user':
        del ??
        ((r) => {
          list = list.filter((m) => m.id !== r.params.user);
          return { status: 204 };
        }),
    },
  });
}

describe('members page: remove', () => {
  it('shows Remove for a human other than the caller, not for an agent or the caller', async () => {
    server();
    renderApp('/orbit/settings/members');
    expect(await screen.findByRole('button', { name: 'Remove Dana' })).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Remove Claude' })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Remove Chen' })).not.toBeInTheDocument();
  });

  it('asks first, says what happens, sends DELETE and the row leaves', async () => {
    const api = server();
    const user = userEvent.setup();
    renderApp('/orbit/settings/members');
    await user.click(await screen.findByRole('button', { name: 'Remove Dana' }));
    const dialog = await screen.findByRole('dialog');
    expect(dialog).toHaveTextContent('tokens stop working');
    expect(dialog).toHaveTextContent('cannot be undone');
    expect(within(dialog).getByRole('button', { name: 'Cancel' })).toHaveFocus();
    expect(callsTo(api, 'DELETE', '/users/u3')).toHaveLength(0);
    await user.click(within(dialog).getByRole('button', { name: 'Remove member' }));
    await waitFor(() =>
      expect(screen.queryByRole('button', { name: 'Remove Dana' })).not.toBeInTheDocument(),
    );
    expect(callsTo(api, 'DELETE', '/users/u3')).toHaveLength(1);
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
  });

  it('Cancel sends nothing', async () => {
    const api = server();
    const user = userEvent.setup();
    renderApp('/orbit/settings/members');
    await user.click(await screen.findByRole('button', { name: 'Remove Dana' }));
    await user.click(within(await screen.findByRole('dialog')).getByRole('button', { name: 'Cancel' }));
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
    expect(callsTo(api, 'DELETE', '/users/u3')).toHaveLength(0);
  });

  it.each([
    [409, 'the last admin of the org cannot be removed'],
    [403, 'You need admin access to remove a member.'],
    [404, 'The server cannot find this member.'],
  ])('shows a fixed text for %i and keeps the dialog', async (status, text) => {
    server(() => ({
      status,
      json: {
        error: status === 409 ? text : 'x',
        code: status === 403 ? 'forbidden' : status === 409 ? 'conflict' : 'not_found',
      },
    }));
    const user = userEvent.setup();
    renderApp('/orbit/settings/members');
    await user.click(await screen.findByRole('button', { name: 'Remove Dana' }));
    await user.click(
      within(await screen.findByRole('dialog')).getByRole('button', { name: 'Remove member' }),
    );
    expect(await screen.findByRole('alert')).toHaveTextContent(text);
    expect(screen.getByRole('dialog')).toBeInTheDocument();
  });
});
