import { screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it } from 'vitest';
import type { Document } from '../../api/types';
import { callsTo, joinServer, page } from '../../test/join';
import type { Handler } from '../../test/mockApi';
import { renderApp } from '../../test/render';

// LAUN-395 (decisions-T134): the subscribe bell on the document page.

const d1: Document = {
  id: 'd1',
  title: 'Runbook',
  content: 'Body',
  contentTruncated: false,
  slug: 'runbook',
  projectId: null,
  teamId: null,
  issueId: null,
  cycleId: null,
  initiativeId: null,
  creator: { id: 'u1', username: 'chen', name: 'Chen' },
  version: 1,
  createdAt: '2026-11-01T00:00:00Z',
  updatedAt: '2026-11-02T00:00:00Z',
  archivedAt: null,
};

function server(subscribed: boolean, extra: Record<string, Handler> = {}) {
  let on = subscribed;
  return joinServer({
    routes: {
      'GET /api/v1/orgs/:org/documents/:document': () => ({ json: d1 }),
      'GET /api/v1/orgs/:org/documents/:document/comments': () => ({ json: page([]) }),
      'GET /api/v1/orgs/:org/documents/:document/subscription': () => ({ json: { subscribed: on } }),
      'PUT /api/v1/orgs/:org/documents/:document/subscription': () => {
        on = true;
        return { json: { subscribed: true } };
      },
      'DELETE /api/v1/orgs/:org/documents/:document/subscription': () => {
        on = false;
        return { status: 204 };
      },
      ...extra,
    },
  });
}

describe('document subscribe bell', () => {
  it('subscribes and unsubscribes', async () => {
    const api = server(false);
    const user = userEvent.setup();
    renderApp('/orbit/documents/d1');
    await user.click(await screen.findByRole('button', { name: 'Subscribe' }));
    expect(await screen.findByRole('button', { name: 'Unsubscribe' })).toBeInTheDocument();
    expect(callsTo(api, 'PUT', '/documents/d1/subscription')).toHaveLength(1);
    await user.click(screen.getByRole('button', { name: 'Unsubscribe' }));
    expect(await screen.findByRole('button', { name: 'Subscribe' })).toBeInTheDocument();
    expect(callsTo(api, 'DELETE', '/documents/d1/subscription')).toHaveLength(1);
  });

  it('shows no control when the server refuses the read (an agent token)', async () => {
    server(false, {
      'GET /api/v1/orgs/:org/documents/:document/subscription': () => ({
        status: 403,
        json: { error: 'no', code: 'forbidden' },
      }),
    });
    renderApp('/orbit/documents/d1');
    await screen.findByRole('heading', { level: 1, name: 'Runbook' });
    await waitFor(() => expect(screen.queryByRole('button', { name: /Subscribe/ })).not.toBeInTheDocument());
  });

  it('says so when a write fails', async () => {
    server(false, {
      'PUT /api/v1/orgs/:org/documents/:document/subscription': () => ({
        status: 500,
        json: { error: 'x', code: 'internal' },
      }),
    });
    const user = userEvent.setup();
    renderApp('/orbit/documents/d1');
    await user.click(await screen.findByRole('button', { name: 'Subscribe' }));
    expect(await screen.findByRole('alert')).toHaveTextContent('Could not save');
  });
});
