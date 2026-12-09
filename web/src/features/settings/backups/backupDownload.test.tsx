import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { renderApp } from '../../../test/render';
import { backupServer, MARKER, status } from './fixtures';

// LAUN-350: the "Download a backup now" card reuses the move export flow (decisions-T46).

const URL = '/orbit/settings/backups';
const EXPORT = 'POST /api/v1/platform/move/export';
const PASS = 'abcd-efgh-ijkl-mnop-qrst-uvwx-yzab-cdef';
const TICKET = 'ticket-secret-value-123';
const started = () => ({
  status: 201,
  json: {
    passphrase: PASS,
    ticket: TICKET,
    downloadPath: `/api/v1/platform/move/export/${TICKET}`,
    filename: 'launchpad-move.lpmove',
    expiresAt: '2026-11-04T10:05:00Z',
    includeAttachments: false,
  },
});

let clicked: HTMLAnchorElement[] = [];
beforeEach(() => {
  clicked = [];
  vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(function (this: HTMLAnchorElement) {
    clicked.push(this);
  });
});
afterEach(() => vi.restoreAllMocks());

describe('Backups: download a backup now', () => {
  it('shows the card with the attachments box off and the restore steps', async () => {
    backupServer();
    renderApp(URL);
    const card = (await screen.findByRole('heading', { name: 'Download a backup now' })).closest('section')!;
    expect(within(card).getByLabelText('Include attachments')).not.toBeChecked();
    expect(within(card).getByRole('button', { name: 'Download backup' })).toBeEnabled();
    expect(card).toHaveTextContent('/setup');
    expect(card).toHaveTextContent('shown one time');
    expect(card).toHaveTextContent('does not clear the “no recent dump” warning');
    expect(within(card).getAllByRole('listitem')).toHaveLength(3);
  });

  it('refuses a person who is not a platform admin and shows no card', async () => {
    const s = backupServer({ platform: false });
    renderApp(URL);
    expect(await screen.findByText('You need platform admin access.')).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Download backup' })).not.toBeInTheDocument();
    expect(s.api.calls.some((c) => c.method === 'POST')).toBe(false);
  });

  it('makes the file, shows the passphrase once and starts the download', async () => {
    const s = backupServer({ routes: { [EXPORT]: started } });
    const user = userEvent.setup();
    renderApp(URL);
    await user.click(await screen.findByRole('button', { name: 'Download backup' }));
    expect(await screen.findByTestId('move-passphrase')).toHaveTextContent(PASS);
    const post = s.api.calls.find((c) => c.method === 'POST' && c.url.pathname.endsWith('/move/export'))!;
    expect(post.body).toEqual({ includeAttachments: false });
    await waitFor(() => expect(clicked).toHaveLength(1));
    expect(clicked[0]!.getAttribute('href')).toContain(`/move/export/${TICKET}`);
    await user.click(screen.getByLabelText('I saved the passphrase in a safe place.'));
    await user.click(screen.getByRole('button', { name: 'Done' }));
    expect(screen.queryByTestId('move-passphrase')).not.toBeInTheDocument();
    expect(document.body.textContent).not.toContain(PASS);
    expect(screen.getByRole('button', { name: 'Download backup' })).toBeInTheDocument();
  });

  it('passes the attachments flag when ticked', async () => {
    const s = backupServer({ routes: { [EXPORT]: started } });
    const user = userEvent.setup();
    renderApp(URL);
    await user.click(await screen.findByLabelText('Include attachments'));
    await user.click(screen.getByRole('button', { name: 'Download backup' }));
    await screen.findByTestId('move-passphrase');
    const post = s.api.calls.find((c) => c.method === 'POST' && c.url.pathname.endsWith('/move/export'))!;
    expect(post.body).toEqual({ includeAttachments: true });
  });

  it('shows a fixed sentence on an error and starts no download', async () => {
    backupServer({
      routes: { [EXPORT]: () => ({ status: 409, json: { error: MARKER, code: 'export_in_progress' } }) },
    });
    const user = userEvent.setup();
    renderApp(URL);
    await user.click(await screen.findByRole('button', { name: 'Download backup' }));
    const card = screen.getByRole('heading', { name: 'Download a backup now' }).closest('section')!;
    expect(await within(card).findByRole('alert')).toHaveTextContent(/Another move file is being made/);
    expect(document.body.textContent).not.toContain(MARKER);
    expect(clicked).toHaveLength(0);
  });

  it('sends one export request for two fast clicks', async () => {
    const s = backupServer({ routes: { [EXPORT]: started } });
    const user = userEvent.setup();
    renderApp(URL);
    await user.dblClick(await screen.findByRole('button', { name: 'Download backup' }));
    await screen.findByTestId('move-passphrase');
    expect(
      s.api.calls.filter((c) => c.method === 'POST' && c.url.pathname.endsWith('/move/export')),
    ).toHaveLength(1);
  });

  it('links the no_recent_dump banner to the card', async () => {
    backupServer({ state: { status: status({ banners: ['no_recent_dump'] }) } });
    renderApp(URL);
    const region = await screen.findByRole('region', { name: 'Backup warnings' });
    const link = within(region).getByRole('link', { name: 'Download a backup by hand' });
    expect(link).toHaveAttribute('href', '#backup-download');
    const heading = screen.getByRole('heading', { name: 'Download a backup now' });
    expect(heading.id).toBe('backup-download');
  });
});
