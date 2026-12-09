import { act, fireEvent, screen, waitFor, within } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import type { Document, Reminder } from '../../api/types';
import { callsTo, joinServer, page } from '../../test/join';
import { makeIssue, projectOf, type Handler } from '../../test/mockApi';
import { renderApp } from '../../test/render';

// LAUN-366 (decisions-T138): the Reminders page, Remind me on the document page, a typed time.

const DOC = '01a00000-0000-7000-8000-0000000000d1';
const PRJ = '01a00000-0000-7000-8000-0000000000a1';
const ISS = '01a00000-0000-7000-8000-0000000000b1';

const doc: Document = {
  id: DOC,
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

const rem = (
  id: string,
  targetType: Reminder['targetType'],
  targetId: string,
  remindAt: string,
): Reminder => ({
  id,
  targetType,
  targetId,
  remindAt,
  createdAt: '2026-11-19T10:00:00Z',
});

function server(initial: Reminder[], extra: Record<string, Handler> = {}) {
  const rows = [...initial];
  const api = joinServer({
    routes: {
      'GET /api/v1/orgs/:org/reminders': () => ({ json: { items: rows } }),
      'GET /api/v1/orgs/:org/documents/:document': () => ({ json: doc }),
      'GET /api/v1/orgs/:org/documents/:document/comments': () => ({ json: page([]) }),
      'GET /api/v1/orgs/:org/documents/:document/subscription': () => ({ json: { subscribed: false } }),
      'GET /api/v1/orgs/:org/issues/:issue': () => ({
        json: makeIssue(7, { id: ISS, identifier: 'ORB-7', title: 'Fix the thing' }),
      }),
      'GET /api/v1/orgs/:org/projects/:project': () => ({
        json: projectOf({ id: PRJ, name: 'Alpha launch', state: 'started' } as never),
      }),
      'PUT /api/v1/orgs/:org/documents/:document/reminder': (r) => {
        const at = (r.body as { remindAt: string }).remindAt;
        rows.push(rem('rd', 'document', DOC, at));
        return { json: rows[rows.length - 1] };
      },
      'DELETE /api/v1/orgs/:org/reminders/:reminder': (r) => {
        const i = rows.findIndex((x) => x.id === r.params.reminder);
        if (i >= 0) rows.splice(i, 1);
        return { status: 204 };
      },
      ...extra,
    },
  });
  return { api, rows };
}

describe('Reminders page', () => {
  it('lists reminders soonest first with titles, and cancels one', async () => {
    const { api } = server([
      rem('r2', 'project', PRJ, '2099-02-01T09:00:00Z'),
      rem('r1', 'issue', ISS, '2099-01-01T09:00:00Z'),
      rem('r3', 'document', DOC, '2099-03-01T09:00:00Z'),
    ]);
    renderApp('/orbit/reminders');
    expect(await screen.findByRole('link', { name: 'ORB-7 Fix the thing' })).toHaveAttribute(
      'href',
      '/orbit/issue/ORB-7',
    );
    expect(await screen.findByRole('link', { name: 'Alpha launch' })).toHaveAttribute(
      'href',
      `/orbit/projects/${PRJ}`,
    );
    expect(await screen.findByRole('link', { name: 'Runbook' })).toHaveAttribute(
      'href',
      `/orbit/documents/${DOC}`,
    );
    const items = screen.getAllByRole('listitem').filter((li) => li.closest('main, section'));
    const names = items.map((li) => within(li).queryByRole('link')?.textContent).filter(Boolean);
    expect(names).toEqual(['ORB-7 Fix the thing', 'Alpha launch', 'Runbook']);
    act(() => screen.getByRole('button', { name: 'Cancel reminder: Alpha launch' }).click());
    await waitFor(() => expect(callsTo(api, 'DELETE', '/reminders/r2')).toHaveLength(1));
    await waitFor(() => expect(screen.queryByRole('link', { name: 'Alpha launch' })).not.toBeInTheDocument());
  });

  it('shows an empty state', async () => {
    server([]);
    renderApp('/orbit/reminders');
    expect(await screen.findByText('No reminders')).toBeInTheDocument();
  });
});

describe('Remind me on a document and a typed time', () => {
  it('sets a reminder on the document page from a typed phrase', async () => {
    const { api } = server([]);
    renderApp(`/orbit/documents/${DOC}`);
    const trigger = await screen.findByRole('button', { name: 'Remind me' });
    act(() => trigger.click());
    act(() => screen.getByRole('menuitem', { name: 'Pick a date and time…' }).click());
    const box = await screen.findByLabelText('Or type a time');
    fireEvent.change(box, { target: { value: 'gibberish' } });
    expect(screen.getByText(/Not understood/)).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Set' })).toBeDisabled();
    fireEvent.change(box, { target: { value: 'in 2 days' } });
    expect(screen.getByRole('button', { name: 'Set' })).toBeEnabled();
    const before = Date.now();
    act(() => screen.getByRole('button', { name: 'Set' }).click());
    await waitFor(() => expect(callsTo(api, 'PUT', `/documents/${DOC}/reminder`)).toHaveLength(1));
    const sent = Date.parse(
      (callsTo(api, 'PUT', `/documents/${DOC}/reminder`)[0]!.body as { remindAt: string }).remindAt,
    );
    expect(Math.abs(sent - (before + 2 * 86_400_000))).toBeLessThan(60_000);
  });

  it('says so when the 200-reminder cap is hit', async () => {
    server([], {
      'PUT /api/v1/orgs/:org/documents/:document/reminder': () => ({
        status: 400,
        json: { error: 'at most 200 pending reminders', code: 'validation_failed' },
      }),
    });
    renderApp(`/orbit/documents/${DOC}`);
    const trigger = await screen.findByRole('button', { name: 'Remind me' });
    act(() => trigger.click());
    act(() => screen.getByRole('menuitem', { name: /Tomorrow, 9:00/ }).click());
    expect(await screen.findByText('You have 200 reminders; cancel one first.')).toBeInTheDocument();
  });
});

describe('Reminders page errors', () => {
  it('shows an error state when the list fails', async () => {
    server([], {
      'GET /api/v1/orgs/:org/reminders': () => ({ status: 403, json: { error: 'no', code: 'forbidden' } }),
    });
    renderApp('/orbit/reminders');
    expect(await screen.findByRole('button', { name: 'Try again' })).toBeInTheDocument();
  });

  it('shows "Not available" for an item that cannot be read', async () => {
    server([rem('r1', 'document', DOC, '2099-03-01T09:00:00Z')], {
      'GET /api/v1/orgs/:org/documents/:document': () => ({
        status: 404,
        json: { error: 'not found', code: 'not_found' },
      }),
    });
    renderApp('/orbit/reminders');
    expect(await screen.findByText('Not available')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Cancel reminder: Not available' })).toBeInTheDocument();
  });
});
