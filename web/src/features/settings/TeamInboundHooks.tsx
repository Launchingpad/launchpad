import { useState } from 'react';
import { ApiError } from '../../api/errors';
import {
  useCreateInboundHook,
  useDeleteInboundHook,
  useInboundHooks,
  usePatchInboundHook,
} from '../../api/queries';
import type { InboundHook, Team } from '../../api/types';
import { apiBase } from '../../env';
import { Dialog } from '../../ui/Dialog';
import ui from '../../styles/ui.module.css';
import styles from './settings.module.css';
import dialogStyles from './automations.module.css';

type Kind = 'generic' | 'sentry';

export function inboundHookErrorText(err: unknown): string {
  if (err instanceof ApiError) {
    if (err.status === 403) return 'You need admin access to change webhooks.';
    if (err.status === 0) return 'Could not reach the server. Nothing changed. Try again.';
    if (err.status === 400 && err.message) return err.message; // the server's own text, already cleaned
  }
  return 'Could not save the webhook. Nothing changed. Try again.';
}

/** The address a sender posts to. The secret goes in the X-Launchpad-Hook-Secret header, never here. */
export function inboundHookUrl(id: string): string {
  return `${apiBase()}/api/v1/hooks/${id}`;
}

/**
 * The inbound webhooks of one team (LAUN-318, decisions-T109). The secret is shown once, in component
 * state only: never in web storage, a URL or an error text.
 */
export function TeamInboundHooksDialog({ team, onClose }: { team: Team; onClose: () => void }) {
  const hooks = useInboundHooks(team.key);
  const create = useCreateInboundHook(team.key);
  const patch = usePatchInboundHook(team.key);
  const remove = useDeleteInboundHook(team.key);
  const [name, setName] = useState('');
  const [kind, setKind] = useState<Kind>('generic');
  const [issued, setIssued] = useState<{ id: string; secret: string } | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [copyNote, setCopyNote] = useState<string | null>(null);
  async function copySecret(text: string) {
    try {
      await navigator.clipboard.writeText(text);
      setCopyNote('Copied.');
    } catch {
      setCopyNote('Could not copy. Select the secret and copy it by hand.');
    }
  }

  function add() {
    setError(null);
    create.mutate(
      { name: name.trim(), kind },
      {
        onSuccess: (h) => {
          setIssued({ id: h.id, secret: h.secret });
          setName('');
        },
        onError: (e) => setError(inboundHookErrorText(e)),
      },
    );
  }
  function toggle(h: InboundHook) {
    setError(null);
    patch.mutate(
      { hook: h.id, body: { enabled: !h.enabled } },
      { onError: (e) => setError(inboundHookErrorText(e)) },
    );
  }
  function rotate(h: InboundHook) {
    if (!window.confirm(`Make a new secret for "${h.name}"? The old secret stops working at once.`)) return;
    setError(null);
    patch.mutate(
      { hook: h.id, body: { rotateSecret: true } },
      {
        onSuccess: (res) => {
          if ('secret' in res) setIssued({ id: res.id, secret: res.secret });
        },
        onError: (e) => setError(inboundHookErrorText(e)),
      },
    );
  }
  function del(h: InboundHook) {
    if (!window.confirm(`Delete the webhook "${h.name}"? A sender that uses it gets 401.`)) return;
    setError(null);
    remove.mutate(h.id, { onError: (e) => setError(inboundHookErrorText(e)) });
  }

  const busy = create.isPending || patch.isPending || remove.isPending;
  return (
    <Dialog title={`Webhooks for ${team.key}`} width={620} onClose={onClose}>
      <div className={dialogStyles.form}>
        <p className={ui.hint}>
          A sender posts JSON to the address of a webhook, with its secret in the{' '}
          <code>X-Launchpad-Hook-Secret</code> header. Each post makes one issue in {team.key}, in the default
          state, with no creator. Kind <em>generic</em> reads <code>title</code>, <code>description</code>,{' '}
          <code>priority</code> and <code>labels</code>; kind <em>sentry</em> reads a Sentry alert.
        </p>
        {issued && (
          <div role="status" className={`${ui.banner}`}>
            <p>
              Copy the secret now. It is not shown again.
              <br />
              Address: <code>{inboundHookUrl(issued.id)}</code>
              <br />
              Secret: <code>{issued.secret}</code>
            </p>
            <button
              type="button"
              className={`${ui.btn} ${ui.ghost}`}
              onClick={() => void copySecret(issued.secret)}
            >
              Copy secret
            </button>{' '}
            {copyNote && <span>{copyNote}</span>}{' '}
            <button
              type="button"
              className={`${ui.btn} ${ui.ghost}`}
              onClick={() => {
                setIssued(null);
                setCopyNote(null);
              }}
            >
              I saved the secret
            </button>
          </div>
        )}
        {hooks.isPending ? (
          <p className={ui.hint}>Loading webhooks.</p>
        ) : hooks.isError ? (
          <p role="alert" className={`${ui.banner} ${ui.errorBanner}`}>
            Could not load the webhooks.
          </p>
        ) : hooks.data.length === 0 ? (
          <p className={ui.hint}>This team has no webhooks.</p>
        ) : (
          <table className={styles.table}>
            <caption className="sr-only">Webhooks of {team.key}</caption>
            <thead>
              <tr>
                <th scope="col">Name</th>
                <th scope="col">Kind</th>
                <th scope="col">State</th>
                <th scope="col">
                  <span className="sr-only">Actions</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {hooks.data.map((h) => (
                <tr key={h.id}>
                  <td>{h.name}</td>
                  <td>{h.kind}</td>
                  <td>{h.enabled ? 'On' : 'Off'}</td>
                  <td>
                    <button
                      type="button"
                      className={`${ui.btn} ${ui.ghost}`}
                      disabled={busy}
                      aria-label={`${h.enabled ? 'Turn off' : 'Turn on'} webhook ${h.name}`}
                      onClick={() => toggle(h)}
                    >
                      {h.enabled ? 'Turn off' : 'Turn on'}
                    </button>
                    <button
                      type="button"
                      className={`${ui.btn} ${ui.ghost}`}
                      disabled={busy}
                      aria-label={`New secret for webhook ${h.name}`}
                      onClick={() => rotate(h)}
                    >
                      New secret
                    </button>
                    <button
                      type="button"
                      className={`${ui.btn} ${ui.ghost}`}
                      disabled={busy}
                      aria-label={`Delete webhook ${h.name}`}
                      onClick={() => del(h)}
                    >
                      Delete
                    </button>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        )}
        <form
          className={dialogStyles.form}
          onSubmit={(e) => {
            e.preventDefault();
            add();
          }}
        >
          <fieldset disabled={busy} className={dialogStyles.fields}>
            <label>
              Name{' '}
              <input
                className={ui.input}
                value={name}
                maxLength={100}
                aria-label="Webhook name"
                onChange={(e) => setName(e.target.value)}
              />
            </label>{' '}
            <label>
              Kind{' '}
              <select
                className={ui.select}
                value={kind}
                aria-label="Webhook kind"
                onChange={(e) => setKind(e.target.value as Kind)}
              >
                <option value="generic">generic</option>
                <option value="sentry">sentry</option>
              </select>
            </label>{' '}
            <button type="submit" className={`${ui.btn} ${ui.primary}`} disabled={name.trim() === ''}>
              Add webhook
            </button>
          </fieldset>
        </form>
        {error && (
          <p role="alert" className={`${ui.banner} ${ui.errorBanner}`}>
            {error}
          </p>
        )}
        <div className={styles.actions}>
          <button type="button" className={`${ui.btn} ${ui.ghost}`} onClick={onClose}>
            Close
          </button>
        </div>
      </div>
    </Dialog>
  );
}
