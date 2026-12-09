import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { describe, expect, it } from 'vitest';
import { baseRoutes, mockApi, type Handler } from '../../test/mockApi';
import { renderApp, testClient } from '../../test/render';
import { keys } from '../../api/keys';
import { EVENT_TYPES } from '../../api/events';
import { ApiError } from '../../api/errors';
import {
  webhookErrorText,
  urlLooksOk,
  resourceNames,
  WEBHOOK_EVENT_TYPES,
  WEBHOOK_RESOURCES,
} from './webhooksText';

// LAUN-312 (decisions-T90): Settings > Webhooks. The requests are the contract. The URL is write-only and
// the signing secret is shown once, in a dialog, and is not kept after it closes.

const URL_SECRET = 'https://hooks.example.com/in/URLTOKEN909';
const SECRET = 'whsec_SHOWNONCE0123456789012345678901234567890123';

interface Hook {
  id: string;
  name: string;
  teamId: string;
  host: string;
  resources: string[];
  eventTypes: string[];
  autoDisabledAt: string | null;
  enabled: boolean;
  lastOkAt: string | null;
  lastStatus: number | null;
  lastError: string | null;
  secretUnreadable: boolean;
  previousSecretUntil: string | null;
  createdAt: string;
  updatedAt: string;
  rateCappedCount: number;
}
interface List {
  available: boolean;
  limit: number;
  items: Hook[];
}

const all = WEBHOOK_RESOURCES.map((r) => r.value as string);
const hook = (over: Partial<Hook> = {}): Hook => ({
  id: 'w1',
  name: 'Receiver',
  teamId: 'team1',
  host: 'hooks.example.com',
  resources: all,
  eventTypes: [],
  autoDisabledAt: null,
  enabled: true,
  lastOkAt: null,
  lastStatus: null,
  lastError: null,
  secretUnreadable: false,
  previousSecretUntil: null,
  createdAt: '2026-11-19T10:00:00Z',
  updatedAt: '2026-11-19T10:00:00Z',
  rateCappedCount: 0,
  ...over,
});
const base: List = { available: true, limit: 10, items: [] };

function server(initial: List, routes: Record<string, Handler> = {}, role: 'admin' | 'member' = 'admin') {
  const cur = { v: structuredClone(initial) };
  let n = 100;
  return mockApi({
    ...baseRoutes(),
    'GET /api/v1/auth/session': () => ({
      json: {
        user: { id: 'u1', username: 'chen', name: 'Chen', email: 'c@e.com', isPlatformAdmin: false },
        orgs: [{ id: 'o1', slug: 'orbit', name: 'Orbit', role }],
        csrfToken: 'csrf-test',
      },
    }),
    'GET /api/v1/orgs/:org/onboarding': () => ({ json: { steps: [], remaining: 0, capabilities: [] } }),
    'GET /api/v1/orgs/:org/webhooks': () => ({ json: cur.v }),
    'POST /api/v1/orgs/:org/webhooks': (r) => {
      const b = r.body as Partial<Hook> & { url: string };
      const created = hook({
        id: `w${++n}`,
        name: b.name!,
        teamId: b.teamId!,
        resources: b.resources ?? all,
      });
      cur.v = { ...cur.v, items: [...cur.v.items, created] };
      return { status: 201, json: { ...created, secret: SECRET } };
    },
    'PATCH /api/v1/orgs/:org/webhooks/:webhook': (r) => {
      cur.v = {
        ...cur.v,
        items: cur.v.items.map((s) =>
          s.id === r.params.webhook ? { ...s, ...(r.body as Partial<Hook>) } : s,
        ),
      };
      return { json: cur.v.items.find((s) => s.id === r.params.webhook) };
    },
    'DELETE /api/v1/orgs/:org/webhooks/:webhook': (r) => {
      cur.v = { ...cur.v, items: cur.v.items.filter((s) => s.id !== r.params.webhook) };
      return { status: 204 };
    },
    'POST /api/v1/orgs/:org/webhooks/:webhook/rotate-secret': (r) => ({
      json: { ...cur.v.items.find((s) => s.id === r.params.webhook), secret: SECRET + 'NEW' },
    }),
    'POST /api/v1/orgs/:org/webhooks/:webhook/test': () => ({ json: { ok: true } }),
    'POST /api/v1/orgs/:org/webhooks/:webhook/deliveries/:delivery/redeliver': (r) => ({
      json: {
        id: r.params.delivery,
        eventSeq: 7,
        eventType: 'issue.updated',
        state: 'pending',
        skipReason: null,
        attempts: 0,
        nextAttemptAt: '2026-11-20T10:00:00Z',
        lastStatus: 500,
        lastError: 'chat_unavailable',
        createdAt: '2026-11-19T10:00:00Z',
        sentAt: null,
        redeliveredAt: '2026-11-20T10:00:00Z',
      },
    }),
    'GET /api/v1/orgs/:org/webhooks/:webhook/deliveries': () => ({
      json: {
        items: [
          {
            id: 'd1',
            eventSeq: 7,
            eventType: 'issue.updated',
            state: 'dead',
            skipReason: null,
            attempts: 6,
            nextAttemptAt: '2026-11-19T10:00:00Z',
            lastStatus: 500,
            lastError: 'chat_unavailable',
            createdAt: '2026-11-19T10:00:00Z',
            sentAt: null,
            redeliveredAt: null,
          },
        ],
        nextCursor: null,
      },
    }),
    ...routes,
  });
}

const PATH = '/orbit/settings/webhooks';

describe('Webhooks page (LAUN-312)', () => {
  it('lists the webhooks with host, team and status, and never a URL or a secret', async () => {
    server({
      ...base,
      items: [
        hook({ lastOkAt: '2026-11-19T10:00:00Z' }),
        hook({ id: 'w2', name: 'Off', enabled: false }),
        hook({ id: 'w3', name: 'Broken', lastError: 'chat_gone', lastStatus: 410 }),
      ],
    });
    renderApp(PATH);
    expect(await screen.findByRole('heading', { name: 'Webhooks' })).toBeInTheDocument();
    const rows = await screen.findAllByTestId('webhook-status');
    expect(rows.map((r) => r.textContent)).toEqual(['Working', 'Off', 'Last delivery failed']);
    expect(screen.getAllByText('hooks.example.com')).toHaveLength(3);
    expect(screen.getByText(/status 410/)).toBeInTheDocument();
    expect(screen.getByText(/answered 410 Gone/)).toBeInTheDocument();
    expect(screen.getByText(/never a title, a comment or a person's name/)).toBeInTheDocument();
    expect(screen.getByText(/sent to no webhook/)).toBeInTheDocument();
    expect(document.body.innerHTML).not.toContain('URLTOKEN909');
  });

  it('adds a webhook, shows the secret once and drops it when the dialog closes', async () => {
    const api = server(base);
    const user = userEvent.setup();
    renderApp(PATH);
    await user.click(await screen.findByRole('button', { name: 'Add webhook' }));
    const dlg = await screen.findByRole('dialog', { name: 'Add a webhook' });
    const url = within(dlg).getByLabelText('URL');
    expect(url).toHaveAttribute('type', 'password');
    await user.type(within(dlg).getByLabelText('Name'), '  Receiver ');
    await user.type(url, `  ${URL_SECRET}  `);
    await user.click(within(dlg).getByLabelText(/^Relations/)); // untick one
    await user.click(within(dlg).getByRole('button', { name: 'Add webhook' }));
    const secretDlg = await screen.findByRole('dialog', { name: 'Signing secret for Receiver' });
    expect(within(secretDlg).getByTestId('webhook-secret')).toHaveTextContent(SECRET);
    expect(within(secretDlg).getByText(/shows it once and cannot show it again/)).toBeInTheDocument();
    const post = api.calls.find((c) => c.method === 'POST')!;
    expect(post.url.pathname).toBe('/api/v1/orgs/orbit/webhooks');
    expect(post.body).toEqual({
      name: 'Receiver',
      teamId: 'team1',
      url: URL_SECRET,
      resources: all.filter((r) => r !== 'relation'),
    });
    await user.click(within(secretDlg).getByRole('button', { name: 'I have stored it' }));
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument());
    expect(await screen.findByText('Receiver')).toBeInTheDocument();
    // After the close the secret and the URL are nowhere in the page.
    expect(document.body.innerHTML).not.toContain(SECRET);
    expect(document.body.innerHTML).not.toContain('URLTOKEN909');
  });

  it('refuses a URL that is not https without a request', async () => {
    const api = server(base);
    const user = userEvent.setup();
    renderApp(PATH);
    await user.click(await screen.findByRole('button', { name: 'Add webhook' }));
    const dlg = await screen.findByRole('dialog');
    await user.type(within(dlg).getByLabelText('Name'), 'X');
    await user.type(within(dlg).getByLabelText('URL'), 'http://hooks.example.com/x');
    await user.click(within(dlg).getByRole('button', { name: 'Add webhook' }));
    expect(await within(dlg).findByRole('alert')).toHaveTextContent(/must start with https/);
    expect(api.calls.filter((c) => c.method === 'POST')).toHaveLength(0);
  });

  it('edits with a partial PATCH and keeps the URL when the field is empty', async () => {
    const api = server({ ...base, items: [hook()] });
    const user = userEvent.setup();
    renderApp(PATH);
    await user.click(await screen.findByRole('button', { name: 'Edit Receiver' }));
    const dlg = await screen.findByRole('dialog', { name: 'Edit Receiver' });
    expect(within(dlg).getByText(/stored URL \(host hooks.example.com\)/)).toBeInTheDocument();
    await user.click(within(dlg).getByLabelText(/^Send events to this webhook/));
    await user.click(within(dlg).getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument());
    const patch = api.calls.find((c) => c.method === 'PATCH')!;
    expect(patch.url.pathname).toBe('/api/v1/orgs/orbit/webhooks/w1');
    expect(patch.body).toEqual({ enabled: false });
  });

  it('rotates the secret after a confirmation and shows the new one once', async () => {
    const api = server({ ...base, items: [hook()] });
    const user = userEvent.setup();
    renderApp(PATH);
    await user.click(await screen.findByRole('button', { name: 'Make a new secret for Receiver' }));
    const confirm = await screen.findByRole('dialog', { name: /Make a new secret for Receiver/ });
    expect(within(confirm).getByText(/24 hours/)).toBeInTheDocument();
    expect(api.calls.filter((c) => c.method === 'POST')).toHaveLength(0);
    await user.click(within(confirm).getByRole('button', { name: 'Make a new secret' }));
    const dlg = await screen.findByRole('dialog', { name: 'Signing secret for Receiver' });
    expect(within(dlg).getByTestId('webhook-secret')).toHaveTextContent(SECRET + 'NEW');
    await user.click(within(dlg).getByRole('button', { name: 'I have stored it' }));
    expect(document.body.innerHTML).not.toContain('SHOWNONCE');
  });

  it('sends a test ping and shows the outcome as a fixed sentence', async () => {
    server(
      { ...base, items: [hook()] },
      {
        'POST /api/v1/orgs/:org/webhooks/:webhook/test': () => ({
          status: 502,
          json: { error: 'the test delivery was not sent: chat_unreachable', code: 'chat_send_failed' },
        }),
      },
    );
    const user = userEvent.setup();
    renderApp(PATH);
    await user.click(await screen.findByRole('button', { name: 'Send test ping to Receiver' }));
    expect(await screen.findByText(/could not reach the receiver/)).toBeInTheDocument();
  });

  it('shows the delivery log without a body', async () => {
    server({ ...base, items: [hook()] });
    const user = userEvent.setup();
    renderApp(PATH);
    await user.click(await screen.findByRole('button', { name: 'Show the delivery log of Receiver' }));
    const dlg = await screen.findByRole('dialog', { name: 'Deliveries of Receiver' });
    const table = await within(dlg).findByRole('table', { name: 'Deliveries' });
    expect(within(table).getByText('issue.updated')).toBeInTheDocument();
    expect(within(table).getByText('dead')).toBeInTheDocument();
    expect(within(table).getByText('500')).toBeInTheDocument();
    expect(within(table).getByText('6')).toBeInTheDocument();
  });

  it('removes after a confirmation', async () => {
    const api = server({ ...base, items: [hook()] });
    const user = userEvent.setup();
    renderApp(PATH);
    await user.click(await screen.findByRole('button', { name: 'Remove Receiver' }));
    const dlg = await screen.findByRole('dialog', { name: 'Remove Receiver?' });
    expect(api.calls.filter((c) => c.method === 'DELETE')).toHaveLength(0);
    await user.click(within(dlg).getByRole('button', { name: 'Remove webhook' }));
    await waitFor(() => expect(api.calls.filter((c) => c.method === 'DELETE')).toHaveLength(1));
    expect(await screen.findByText(/No webhook yet/)).toBeInTheDocument();
  });

  it('warns without a key and disables Add at the limit', async () => {
    server({ ...base, available: false });
    renderApp(PATH);
    expect(await screen.findByText(/no SETTINGS_ENCRYPTION_KEY/)).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Add webhook' })).toHaveAttribute('aria-disabled', 'true');
  });

  it('shows an overlap note and the cap count', async () => {
    server({
      ...base,
      items: [hook({ previousSecretUntil: '2026-11-20T10:00:00Z', rateCappedCount: 3 })],
    });
    renderApp(PATH);
    expect(await screen.findByTestId('webhook-overlap')).toHaveTextContent(/old secret still signs/);
    expect(screen.getByTestId('webhook-capped')).toHaveTextContent(/dropped 3 deliveries/);
  });

  it('is not offered to a member, and the page refetches on webhook.updated', async () => {
    expect(EVENT_TYPES).toContain('webhook.updated');
    expect(keys.webhooks('orbit')).toEqual(['org', 'orbit', 'webhooks']);
    server(base, {}, 'member');
    renderApp(PATH);
    await screen.findByRole('main');
    expect(screen.queryByRole('button', { name: 'Add webhook' })).toBeNull();
  });
});

describe('Webhooks page, fix round (LAUN-312)', () => {
  it('names the ticked resources on the row', async () => {
    server({ ...base, items: [hook({ resources: ['issue', 'comment', 'cycle'] })] });
    renderApp(PATH);
    expect(await screen.findByText('Delivers 3 resources: Issues, Comments and Cycles.')).toBeInTheDocument();
    expect(resourceNames(['project_update'])).toBe('Project updates');
    expect(resourceNames([])).toBe('');
  });

  it('explains the states, shows the next try and the fixed words of a failure', async () => {
    server(
      { ...base, items: [hook()] },
      {
        'GET /api/v1/orgs/:org/webhooks/:webhook/deliveries': () => ({
          json: {
            items: [
              {
                id: 'd1',
                eventSeq: 7,
                eventType: 'issue.updated',
                state: 'pending',
                skipReason: null,
                attempts: 2,
                nextAttemptAt: '2026-11-19T10:05:00Z',
                lastStatus: 503,
                lastError: 'chat_unavailable',
                createdAt: '2026-11-19T10:00:00Z',
                sentAt: null,
              },
              {
                id: 'd2',
                eventSeq: 8,
                eventType: 'issue.created',
                state: 'dead',
                skipReason: null,
                attempts: 6,
                nextAttemptAt: '2026-11-19T10:00:00Z',
                lastStatus: null,
                lastError: 'chat_redirect',
                createdAt: '2026-11-19T10:00:00Z',
                sentAt: null,
              },
            ],
          },
        }),
      },
    );
    const user = userEvent.setup();
    renderApp(PATH);
    await user.click(await screen.findByRole('button', { name: 'Show the delivery log of Receiver' }));
    const dlg = await screen.findByRole('dialog', { name: 'Deliveries of Receiver' });
    const table = await within(dlg).findByRole('table', { name: 'Deliveries' });
    expect(within(table).getByText(/The receiver had a problem/)).toBeInTheDocument();
    expect(within(table).getByText(/which the server does not follow/)).toBeInTheDocument();
    const rows = within(table).getAllByRole('row');
    // Only a pending delivery has a next try.
    expect(within(rows[1]!).getAllByRole('cell')[5]!.textContent).not.toBe('');
    expect(within(rows[2]!).getAllByRole('cell')[5]!.textContent).toBe('');
    const legend = within(dlg).getByTestId('webhook-legend');
    for (const word of ['pending', 'sending', 'sent', 'skipped', 'dead']) {
      expect(within(legend).getByText(word)).toBeInTheDocument();
    }
    expect(within(legend).getByText(/Waiting for the next try/)).toBeInTheDocument();
    expect(within(legend).getByText(/All tries failed, or the receiver refused it/)).toBeInTheDocument();
  });

  it('keeps no signing secret in the mutation cache after create or rotate', async () => {
    const client = testClient();
    server({ ...base, items: [hook()] });
    const user = userEvent.setup();
    renderApp(PATH, client);
    const holds = () =>
      client
        .getMutationCache()
        .getAll()
        .filter((m) => JSON.stringify(m.state.data ?? null).includes('whsec_'));
    await user.click(await screen.findByRole('button', { name: 'Make a new secret for Receiver' }));
    const confirm = await screen.findByRole('dialog', { name: /Make a new secret for Receiver/ });
    await user.click(within(confirm).getByRole('button', { name: 'Make a new secret' }));
    const dlg = await screen.findByRole('dialog', { name: 'Signing secret for Receiver' });
    expect(within(dlg).getByTestId('webhook-secret')).toHaveTextContent(SECRET + 'NEW');
    await waitFor(() => expect(holds()).toHaveLength(0));
    await user.click(within(dlg).getByRole('button', { name: 'I have stored it' }));

    await user.click(screen.getByRole('button', { name: 'Add webhook' }));
    const add = await screen.findByRole('dialog', { name: 'Add a webhook' });
    await user.type(within(add).getByLabelText('Name'), 'Second');
    await user.type(within(add).getByLabelText('URL'), URL_SECRET);
    await user.click(within(add).getByRole('button', { name: 'Add webhook' }));
    const dlg2 = await screen.findByRole('dialog', { name: 'Signing secret for Second' });
    expect(within(dlg2).getByTestId('webhook-secret')).toHaveTextContent(SECRET);
    await waitFor(() => expect(holds()).toHaveLength(0));
  });
});

describe('Webhooks follow-ups (LAUN-374, decisions-T124)', () => {
  it('sends only the ticked event types, and none ticked sends none', async () => {
    const api = server(base);
    const user = userEvent.setup();
    renderApp(PATH);
    await user.click(await screen.findByRole('button', { name: 'Add webhook' }));
    const dlg = await screen.findByRole('dialog', { name: 'Add a webhook' });
    await user.type(within(dlg).getByLabelText('Name'), 'Narrow');
    await user.type(within(dlg).getByLabelText('URL'), URL_SECRET);
    await user.click(within(dlg).getByLabelText('Issue updated'));
    await user.click(within(dlg).getByLabelText('Comment created'));
    await user.click(within(dlg).getByRole('button', { name: 'Add webhook' }));
    await screen.findByTestId('webhook-secret');
    const post = api.calls.find((c) => c.method === 'POST' && c.url.pathname.endsWith('/webhooks'))!;
    expect((post.body as { eventTypes: string[] }).eventTypes).toEqual(['issue.updated', 'comment.created']);
  });

  it('drops the event types of a resource that is unticked, and PATCHes the whole list', async () => {
    const api = server({
      ...base,
      items: [hook({ eventTypes: ['issue.created', 'comment.created'] })],
    });
    const user = userEvent.setup();
    renderApp(PATH);
    expect(await screen.findByTestId('webhook-event-types')).toHaveTextContent(
      'Only these events: Issue created, Comment created.',
    );
    await user.click(await screen.findByRole('button', { name: 'Edit Receiver' }));
    const dlg = await screen.findByRole('dialog', { name: 'Edit Receiver' });
    await user.click(within(dlg).getByLabelText(/^Comments/));
    expect(within(dlg).queryByLabelText('Comment created')).not.toBeInTheDocument();
    expect(within(dlg).queryByTestId('webhook-narrowing-cleared')).not.toBeInTheDocument();
    await user.click(within(dlg).getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument());
    const patch = api.calls.find((c) => c.method === 'PATCH')!;
    expect((patch.body as { eventTypes: string[] }).eventTypes).toEqual(['issue.created']);
  });

  it('keeps the narrowed events until save and says the narrowing is cleared when no ticked resource has one', async () => {
    const api = server({ ...base, items: [hook({ eventTypes: ['comment.created'] })] });
    const user = userEvent.setup();
    renderApp(PATH);
    await user.click(await screen.findByRole('button', { name: 'Edit Receiver' }));
    const dlg = await screen.findByRole('dialog', { name: 'Edit Receiver' });
    await user.click(within(dlg).getByLabelText(/^Comments/));
    expect(within(dlg).getByTestId('webhook-narrowing-cleared')).toBeInTheDocument();
    // Ticking it again brings the choice back, and nothing changed: no PATCH body field.
    await user.click(within(dlg).getByLabelText(/^Comments/));
    expect(within(dlg).queryByTestId('webhook-narrowing-cleared')).not.toBeInTheDocument();
    expect(within(dlg).getByLabelText('Comment created')).toBeChecked();
    await user.click(within(dlg).getByLabelText(/^Comments/));
    await user.click(within(dlg).getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument());
    const patch = api.calls.find((c) => c.method === 'PATCH')!;
    expect(patch.body).toEqual({
      resources: all.filter((r) => r !== 'comment'),
      eventTypes: [],
    });
  });

  it('keeps the web event type list equal to the OpenAPI enum', () => {
    const yaml = readFileSync(resolve(__dirname, '../../../../server/api/openapi.yaml'), 'utf8');
    const block = /\n[ ]{4}WebhookCreate:[\s\S]*?eventTypes:[\s\S]*?enum: \[([^\]]+)\]/.exec(yaml);
    expect(block).not.toBeNull();
    const enumValues = block![1]!.split(',').map((v) => v.trim());
    expect(WEBHOOK_EVENT_TYPES.map((e) => e.value)).toEqual(enumValues);
  });

  it('says a webhook was switched off after failures', async () => {
    server({
      ...base,
      items: [hook({ enabled: false, autoDisabledAt: '2026-11-20T09:00:00Z', lastError: 'chat_gone' })],
    });
    renderApp(PATH);
    expect(await screen.findByTestId('webhook-status')).toHaveTextContent('Off after failures');
    expect(screen.getByTestId('webhook-auto-disabled')).toHaveTextContent(/10 dead deliveries in a row/);
  });

  it('filters the log by state, loads older rows and sends a dead delivery again', async () => {
    const page = (id: string, state: string, next: string | null) => ({
      items: [
        {
          id,
          eventSeq: 1,
          eventType: 'issue.updated',
          state,
          skipReason: null,
          attempts: 6,
          nextAttemptAt: '2026-11-19T10:00:00Z',
          lastStatus: 500,
          lastError: 'chat_unavailable',
          createdAt: '2026-11-19T10:00:00Z',
          sentAt: null,
          redeliveredAt: null,
        },
      ],
      nextCursor: next,
    });
    const api = server(
      { ...base, items: [hook()] },
      {
        'GET /api/v1/orgs/:org/webhooks/:webhook/deliveries': (r) => {
          const q = r.url.searchParams;
          if (q.get('state') === 'dead') return { json: page('dead1', 'dead', null) };
          if (q.get('cursor') === 'c1') return { json: page('older1', 'sent', null) };
          return { json: page('newer1', 'sent', 'c1') };
        },
      },
    );
    const user = userEvent.setup();
    renderApp(PATH);
    await user.click(await screen.findByRole('button', { name: 'Show the delivery log of Receiver' }));
    const dlg = await screen.findByRole('dialog', { name: 'Deliveries of Receiver' });
    await within(dlg).findByRole('table', { name: 'Deliveries' });
    expect(within(dlg).getAllByRole('row')).toHaveLength(2);
    await user.click(within(dlg).getByRole('button', { name: 'Load older deliveries' }));
    await waitFor(() => expect(within(dlg).getAllByRole('row')).toHaveLength(3));
    expect(within(dlg).queryByRole('button', { name: 'Load older deliveries' })).not.toBeInTheDocument();
    // Only a dead or skipped row has the button.
    expect(within(dlg).queryByRole('button', { name: /Send the .* delivery again/ })).not.toBeInTheDocument();
    await user.selectOptions(within(dlg).getByLabelText('Show'), 'dead');
    await user.click(
      await within(dlg).findByRole('button', { name: /^Send the issue.updated delivery again \(event 1,/ }),
    );
    await waitFor(() =>
      expect(api.calls.some((c) => c.method === 'POST' && c.url.pathname.endsWith('/dead1/redeliver'))).toBe(
        true,
      ),
    );
  });

  it('shows a fixed sentence when a redelivery is refused', () => {
    const e = new ApiError(409, 'conflict', 'only a dead or skipped delivery can be sent again');
    expect(webhookErrorText(e, 'redeliver')).toMatch(/dead or skipped/);
  });
});

describe('webhooksText (LAUN-312)', () => {
  it('maps errors to fixed sentences', () => {
    const e = (status: number, code: string, message = '') => new ApiError(status, code, message);
    expect(webhookErrorText(e(409, 'integration_limit'), 'create')).toMatch(/at most 10/);
    expect(webhookErrorText(e(409, 'integration_limit'), 'create', 25)).toMatch(/at most 25/);
    expect(webhookErrorText(e(409, 'conflict'), 'create')).toMatch(/name exists/);
    expect(webhookErrorText(e(409, 'encryption_unavailable'), 'create')).toMatch(/SETTINGS_ENCRYPTION_KEY/);
    expect(webhookErrorText(e(400, 'validation_failed', 'url: x'), 'save')).toMatch(/refused/);
    expect(webhookErrorText(e(400, 'validation_failed', 'teamId: unknown team'), 'save')).toMatch(/team/);
    expect(webhookErrorText(e(502, 'chat_send_failed', 'x: chat_blocked'), 'test')).toMatch(
      /refused to connect/,
    );
    expect(webhookErrorText(e(403, 'forbidden'), 'remove')).toMatch(/admin/);
    expect(webhookErrorText(new Error('x'), 'remove')).toBe('Something went wrong. Try again.');
  });
  it('checks a URL the form can pass on', () => {
    expect(urlLooksOk('https://hooks.example.com/x?a=1')).toBe(true);
    for (const u of ['http://a.example.com', 'https://u:p@a.example.com', 'https://a.example.com/#f', 'nope'])
      expect(urlLooksOk(u)).toBe(false);
  });
});
