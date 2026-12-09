import { useEffect, useRef, useState, type FormEvent } from 'react';
import {
  useCreateWebhook,
  useRedeliverWebhook,
  useRemoveWebhook,
  useRotateWebhookSecret,
  useTeams,
  useTestWebhook,
  useUpdateWebhook,
  useWebhookDeliveries,
  useWebhooks,
} from '../../api/queries';
import type { Webhook, WebhookList, WebhookPatch } from '../../api/types';
import { Dialog } from '../../ui/Dialog';
import { Spinner } from '../../ui/States';
import { FixedError } from './FixedError';
import { SettingsCard, SettingsPage, SettingsSection } from './SettingsParts';
import {
  DELIVERY_FILTERS,
  SKIP_WORDS,
  URL_PROBLEM,
  WEBHOOK_AUTO_DISABLE_AFTER,
  WEBHOOK_EVENT_TYPES,
  WEBHOOK_LIMIT_FALLBACK,
  WEBHOOK_MAX_NAME,
  WEBHOOK_RESOURCES,
  WEBHOOK_WORDS,
  DELIVERY_STATES,
  resourceNames,
  urlLooksOk,
  webhookErrorText,
} from './webhooksText';
import org from './organisation.module.css';
import styles from './chatServices.module.css';
import ui from '../../styles/ui.module.css';

function when(iso: string): string {
  return new Date(iso).toLocaleString(undefined, { dateStyle: 'medium', timeStyle: 'short' });
}

type TeamRef = { id: string; key: string; name: string };

function eventLabel(value: string): string {
  return WEBHOOK_EVENT_TYPES.find((e) => e.value === value)?.label ?? value;
}

/**
 * Settings, Webhooks (LAUN-312, decisions-T90): up to ten outbound webhooks for the org, each in one team.
 * A webhook gets the signed events of its team for the resources you tick. The URL is a secret and is
 * write-only (the page shows the host). The signing secret is shown once, when it is made or rotated.
 */
export function WebhooksPage() {
  const list = useWebhooks();
  return (
    <SettingsPage
      title="Webhooks"
      description="Send the events of one team to your own service as signed HTTPS posts. A post holds ids and field names, never a title, a comment or a person's name: call the API with a token to read those. Each post carries a signature that proves it came from this server."
    >
      <div className={org.touch}>
        {list.isPending ? (
          <Spinner label="Loading the webhooks" />
        ) : list.isError ? (
          <FixedError
            title="Could not load the webhooks"
            error={list.error}
            onRetry={() => void list.refetch()}
          />
        ) : (
          <WebhooksBody data={list.data} />
        )}
      </div>
    </SettingsPage>
  );
}

type Dlg = { mode: 'create' } | { mode: 'edit'; id: string } | null;

function statusOf(s: Webhook): { text: string; tone: 'ok' | 'fail' | 'warn' | 'off' | 'plain' } {
  if (!s.enabled && s.autoDisabledAt) return { text: 'Off after failures', tone: 'fail' };
  if (!s.enabled) return { text: 'Off', tone: 'off' };
  if (s.secretUnreadable) return { text: 'Unreadable', tone: 'warn' };
  if (s.lastError) return { text: 'Last delivery failed', tone: 'fail' };
  if (s.lastOkAt) return { text: 'Working', tone: 'ok' };
  return { text: 'Not used yet', tone: 'plain' };
}

function WebhooksBody({ data }: { data: WebhookList }) {
  const remove = useRemoveWebhook();
  const test = useTestWebhook();
  const rotate = useRotateWebhookSecret();
  const teams = useTeams();
  const [dlg, setDlg] = useState<Dlg>(null);
  const [confirm, setConfirm] = useState<Webhook | null>(null);
  const [confirmRotate, setConfirmRotate] = useState<Webhook | null>(null);
  const [log, setLog] = useState<Webhook | null>(null);
  const [secret, setSecret] = useState<{ name: string; value: string } | null>(null);
  const [banner, setBanner] = useState<string | null>(null);
  const [results, setResults] = useState<Record<string, { ok: boolean; text: string }>>({});
  const [testing, setTesting] = useState<string | null>(null);
  const flying = useRef({ test: false, remove: false, rotate: false });
  const limit = data.limit || WEBHOOK_LIMIT_FALLBACK;
  const full = data.items.length >= limit;
  const editing = dlg?.mode === 'edit' ? data.items.find((s) => s.id === dlg.id) : undefined;

  async function runTest(s: Webhook) {
    if (flying.current.test) return;
    flying.current.test = true;
    setTesting(s.id);
    setResults((r) => {
      const { [s.id]: _gone, ...rest } = r;
      return rest;
    });
    try {
      await test.mutateAsync(s.id);
      setResults((r) => ({ ...r, [s.id]: { ok: true, text: 'Test ping delivered.' } }));
    } catch (err) {
      setResults((r) => ({ ...r, [s.id]: { ok: false, text: webhookErrorText(err, 'test') } }));
    } finally {
      flying.current.test = false;
      setTesting(null);
    }
  }

  async function doRemove(s: Webhook) {
    if (flying.current.remove) return;
    flying.current.remove = true;
    setBanner(null);
    try {
      await remove.mutateAsync(s.id);
    } catch (err) {
      setBanner(webhookErrorText(err, 'remove'));
    } finally {
      flying.current.remove = false;
      setConfirm(null);
    }
  }

  async function doRotate(s: Webhook) {
    if (flying.current.rotate) return;
    flying.current.rotate = true;
    setBanner(null);
    try {
      const made = await rotate.mutateAsync(s.id);
      setConfirmRotate(null);
      setSecret({ name: s.name, value: made.secret });
      rotate.reset(); // the hook must not keep the secret
    } catch (err) {
      setConfirmRotate(null);
      setBanner(webhookErrorText(err, 'rotate'));
    } finally {
      flying.current.rotate = false;
    }
  }

  return (
    <>
      {!data.available && (
        <p role="alert" className={`${ui.banner} ${ui.errorBanner}`}>
          This server has no SETTINGS_ENCRYPTION_KEY, so it cannot store a webhook. Ask the person who runs
          the server to set it.
        </p>
      )}
      {banner && (
        <p role="alert" className={`${ui.banner} ${ui.errorBanner}`}>
          {banner}
        </p>
      )}
      <SettingsSection
        title="Webhooks"
        description="Each webhook receives the events of its own team for the resources you tick. An event that belongs to no team (a project with no team, for example) is sent to no webhook, and a relation between two teams is sent to none. A webhook you switch off, move to another team or give a new URL drops the deliveries that are waiting. A failed delivery is retried a few times over about 15 hours."
      >
        <SettingsCard>
          {data.items.length === 0 ? (
            <p className={styles.empty}>No webhook yet. Add one to start sending events.</p>
          ) : (
            <ul className={styles.list} aria-label="Webhooks">
              {data.items.map((s) => (
                <WebhookRow
                  key={s.id}
                  s={s}
                  teamName={teams.data?.find((t) => t.id === s.teamId)?.name}
                  result={results[s.id]}
                  testing={testing === s.id}
                  onEdit={() => {
                    setBanner(null);
                    setDlg({ mode: 'edit', id: s.id });
                  }}
                  onTest={() => void runTest(s)}
                  onRotate={() => {
                    setBanner(null);
                    setConfirmRotate(s);
                  }}
                  onLog={() => setLog(s)}
                  onRemove={() => {
                    setBanner(null);
                    setConfirm(s);
                  }}
                />
              ))}
            </ul>
          )}
        </SettingsCard>
        <div className={styles.addBar}>
          <button
            type="button"
            className={`${ui.btn} ${ui.primary}`}
            aria-disabled={full || !data.available || undefined}
            onClick={() => {
              if (full || !data.available) return;
              setBanner(null);
              setDlg({ mode: 'create' });
            }}
          >
            Add webhook
          </button>
          <span className={org.hint}>
            {full
              ? `You have ${limit} webhooks, the most an org may have. Remove one to add another.`
              : `${data.items.length} of ${limit} webhooks.`}
          </span>
        </div>
      </SettingsSection>

      {dlg && (dlg.mode === 'create' || editing) && (
        <WebhookDialog
          key={dlg.mode === 'edit' ? dlg.id : 'create'}
          hook={editing}
          teams={teams.data ?? []}
          available={data.available}
          limit={limit}
          onSecret={(name, value) => setSecret({ name, value })}
          onClose={() => setDlg(null)}
        />
      )}
      {confirm && (
        <Dialog title={`Remove ${confirm.name}?`} width={460} onClose={() => setConfirm(null)}>
          <p>
            This deletes the stored URL, the secrets, the delivery log and the deliveries that are waiting.
            Your receiver is not changed.
          </p>
          <div className={styles.dlgActions}>
            <button
              type="button"
              className={`${ui.btn} ${ui.ghost}`}
              onClick={() => setConfirm(null)}
              data-autofocus
            >
              Cancel
            </button>
            <button
              type="button"
              className={`${ui.btn} ${ui.danger}`}
              aria-disabled={remove.isPending || undefined}
              onClick={() => !remove.isPending && void doRemove(confirm)}
            >
              {remove.isPending ? 'Removing…' : 'Remove webhook'}
            </button>
          </div>
        </Dialog>
      )}
      {confirmRotate && (
        <Dialog
          title={`Make a new secret for ${confirmRotate.name}?`}
          width={480}
          onClose={() => setConfirmRotate(null)}
        >
          <p>
            Launchpad makes a new signing secret and shows it once. For 24 hours every delivery is signed with
            the new and the old secret, so your receiver can switch without a gap. Then the old secret stops.
          </p>
          <div className={styles.dlgActions}>
            <button
              type="button"
              className={`${ui.btn} ${ui.ghost}`}
              onClick={() => setConfirmRotate(null)}
              data-autofocus
            >
              Cancel
            </button>
            <button
              type="button"
              className={`${ui.btn} ${ui.primary}`}
              aria-disabled={rotate.isPending || undefined}
              onClick={() => !rotate.isPending && void doRotate(confirmRotate)}
            >
              {rotate.isPending ? 'Working…' : 'Make a new secret'}
            </button>
          </div>
        </Dialog>
      )}
      {secret && <SecretDialog name={secret.name} value={secret.value} onClose={() => setSecret(null)} />}
      {log && <LogDialog hook={log} onClose={() => setLog(null)} />}
    </>
  );
}

function WebhookRow({
  s,
  teamName,
  result,
  testing,
  onEdit,
  onTest,
  onRotate,
  onLog,
  onRemove,
}: {
  s: Webhook;
  teamName: string | undefined;
  result: { ok: boolean; text: string } | undefined;
  testing: boolean;
  onEdit: () => void;
  onTest: () => void;
  onRotate: () => void;
  onLog: () => void;
  onRemove: () => void;
}) {
  const st = statusOf(s);
  const chip =
    st.tone === 'fail'
      ? `${styles.chip} ${styles.chipFail}`
      : st.tone === 'warn'
        ? `${styles.chip} ${styles.chipWarn}`
        : st.tone === 'off'
          ? `${styles.chip} ${styles.chipOff}`
          : styles.chip;
  const n = s.resources.length;
  return (
    <li className={styles.row} data-webhook={s.id}>
      <div className={styles.head}>
        <span className={styles.name}>{s.name}</span>
        <span className={styles.host}>{s.host}</span>
        <span className={styles.kind} data-testid="webhook-team">
          Team {teamName ?? '…'}
        </span>
        <span className={chip} data-testid="webhook-status">
          {st.text}
        </span>
      </div>
      <div className={styles.detail}>
        <p>
          {n === 0
            ? 'No resource is ticked, so nothing is delivered.'
            : `Delivers ${n} ${n === 1 ? 'resource' : 'resources'}: ${resourceNames(s.resources)}.`}
        </p>
        {s.eventTypes.length > 0 && (
          <p data-testid="webhook-event-types">
            Only these events: {s.eventTypes.map((v) => eventLabel(v)).join(', ')}.
          </p>
        )}
        {!s.enabled && s.autoDisabledAt && (
          <p className={styles.problem} role="status" data-testid="webhook-auto-disabled">
            Launchpad switched this webhook off on {when(s.autoDisabledAt)} after {WEBHOOK_AUTO_DISABLE_AFTER}{' '}
            dead deliveries in a row. Fix the receiver, then edit the webhook and switch it on. You can send
            the dead deliveries again from the delivery log.
          </p>
        )}
        {s.secretUnreadable && <p className={styles.problem}>{WEBHOOK_WORDS.chat_unreadable}</p>}
        {s.lastError ? (
          <p className={styles.problem}>
            Last delivery failed{s.lastStatus ? ` (status ${s.lastStatus})` : ''}.{' '}
            {WEBHOOK_WORDS[s.lastError] ?? 'The receiver did not accept it.'}
          </p>
        ) : s.lastOkAt ? (
          <p>Last delivery worked on {when(s.lastOkAt)}.</p>
        ) : (
          <p>Nothing has been delivered yet.</p>
        )}
        {s.previousSecretUntil && (
          <p data-testid="webhook-overlap">
            The old secret still signs deliveries until {when(s.previousSecretUntil)}.
          </p>
        )}
        {s.rateCappedCount > 0 && (
          <p className={styles.problem} data-testid="webhook-capped">
            The hourly cap dropped {s.rateCappedCount} {s.rateCappedCount === 1 ? 'delivery' : 'deliveries'}{' '}
            in the last day.
          </p>
        )}
      </div>
      <div className={styles.rowActions}>
        <button type="button" className={ui.btn} aria-label={`Edit ${s.name}`} onClick={onEdit}>
          Edit
        </button>
        <button
          type="button"
          className={ui.btn}
          aria-label={`Send test ping to ${s.name}`}
          aria-disabled={testing || s.secretUnreadable || undefined}
          onClick={() => {
            if (!testing && !s.secretUnreadable) onTest();
          }}
        >
          {testing ? 'Sending…' : 'Send test'}
        </button>
        <button
          type="button"
          className={ui.btn}
          aria-label={`Make a new secret for ${s.name}`}
          onClick={onRotate}
        >
          Rotate secret
        </button>
        <button
          type="button"
          className={ui.btn}
          aria-label={`Show the delivery log of ${s.name}`}
          onClick={onLog}
        >
          Deliveries
        </button>
        <button
          type="button"
          className={`${ui.btn} ${ui.danger}`}
          aria-label={`Remove ${s.name}`}
          onClick={onRemove}
        >
          Remove
        </button>
      </div>
      <div role="status" aria-live="polite" className={styles.result} data-testid="webhook-test-result">
        {result && <p className={result.ok ? undefined : `${ui.banner} ${ui.errorBanner}`}>{result.text}</p>}
      </div>
    </li>
  );
}

/** Add (no `hook`) or change a webhook. The URL is typed here and never shown again. */
function WebhookDialog({
  hook,
  teams,
  available,
  limit,
  onSecret,
  onClose,
}: {
  hook: Webhook | undefined;
  teams: TeamRef[];
  available: boolean;
  limit: number;
  onSecret: (name: string, value: string) => void;
  onClose: () => void;
}) {
  const create = useCreateWebhook();
  const update = useUpdateWebhook();
  const editing = hook !== undefined;
  const [name, setName] = useState(hook?.name ?? '');
  const [url, setUrl] = useState('');
  const [pickedTeam, setPickedTeam] = useState(hook?.teamId ?? '');
  const teamId = pickedTeam !== '' ? pickedTeam : (teams[0]?.id ?? '');
  const [picked, setPicked] = useState<string[]>(hook?.resources ?? WEBHOOK_RESOURCES.map((r) => r.value));
  const [pickedEvents, setPickedEvents] = useState<string[]>(hook?.eventTypes ?? []);
  const [enabled, setEnabled] = useState(hook?.enabled ?? true);
  const [problem, setProblem] = useState<{ field: 'name' | 'url'; text: string } | null>(null);
  const [banner, setBanner] = useState<string | null>(null);
  const nameRef = useRef<HTMLInputElement>(null);
  const urlRef = useRef<HTMLInputElement>(null);
  const flying = useRef(false);
  const busy = create.isPending || update.isPending;
  const activeEvents = pickedEvents.filter((v) => picked.some((r) => v.startsWith(`${r}.`)));
  const narrowingCleared = pickedEvents.length > 0 && activeEvents.length === 0;

  function toggle(value: string, on: boolean) {
    setPicked((p) =>
      WEBHOOK_RESOURCES.map((r) => r.value as string).filter((v) => (v === value ? on : p.includes(v))),
    );
    // The narrowed events are kept (and come back when the resource is ticked again); only the save
    // drops those of an unticked resource, and the hint below says so.
    setBanner(null);
  }

  function toggleEvent(value: string, on: boolean) {
    setPickedEvents((p) =>
      WEBHOOK_EVENT_TYPES.map((e) => e.value).filter((v) => (v === value ? on : p.includes(v))),
    );
    setBanner(null);
  }

  async function submit(e: FormEvent) {
    e.preventDefault();
    if (flying.current || busy || !available) return;
    setBanner(null);
    setProblem(null);
    const n = name.trim();
    if (n === '' || [...n].length > WEBHOOK_MAX_NAME) {
      setProblem({ field: 'name', text: `Give the webhook a name of 1 to ${WEBHOOK_MAX_NAME} characters.` });
      nameRef.current?.focus();
      return;
    }
    if (teamId === '') {
      setBanner('Choose the team this webhook sends events for.');
      return;
    }
    const u = url.trim();
    if (!editing && u === '') {
      setProblem({ field: 'url', text: 'Enter the URL of your receiver.' });
      urlRef.current?.focus();
      return;
    }
    if (u !== '' && !urlLooksOk(u)) {
      setProblem({ field: 'url', text: URL_PROBLEM });
      urlRef.current?.focus();
      return;
    }
    flying.current = true;
    try {
      if (!editing) {
        const made = await create.mutateAsync({
          name: n,
          teamId,
          url: u,
          resources: picked as WebhookPatch['resources'],
          ...(activeEvents.length > 0 ? { eventTypes: activeEvents as WebhookPatch['eventTypes'] } : {}),
          ...(enabled ? {} : { enabled: false }),
        });
        onSecret(made.name, made.secret);
        create.reset(); // the hook must not keep the secret
      } else {
        const patch: WebhookPatch = {};
        if (n !== hook.name) patch.name = n;
        if (teamId !== hook.teamId) patch.teamId = teamId;
        if (enabled !== hook.enabled) patch.enabled = enabled;
        if (picked.join(',') !== hook.resources.join(','))
          patch.resources = picked as WebhookPatch['resources'];
        if (activeEvents.join(',') !== hook.eventTypes.join(','))
          patch.eventTypes = activeEvents as WebhookPatch['eventTypes'];
        if (u !== '') patch.url = u;
        if (Object.keys(patch).length > 0) await update.mutateAsync({ id: hook.id, patch });
      }
      onClose();
    } catch (err) {
      setBanner(webhookErrorText(err, editing ? 'save' : 'create', limit));
    } finally {
      flying.current = false;
    }
  }

  return (
    <Dialog
      title={editing ? `Edit ${hook.name}` : 'Add a webhook'}
      width={560}
      onClose={onClose}
      className={styles.dlg}
    >
      <form
        onSubmit={(e) => void submit(e)}
        noValidate
        className={styles.fields}
        aria-label={editing ? 'Edit webhook' : 'Add webhook'}
      >
        {banner && (
          <p role="alert" className={`${ui.banner} ${ui.errorBanner}`}>
            {banner}
          </p>
        )}
        <div className={ui.field}>
          <label htmlFor="wh-name">Name</label>
          <input
            id="wh-name"
            ref={nameRef}
            data-autofocus=""
            className={ui.input}
            type="text"
            maxLength={WEBHOOK_MAX_NAME}
            autoComplete="off"
            value={name}
            onChange={(e) => {
              setName(e.target.value);
              setProblem(null);
            }}
            aria-invalid={problem?.field === 'name'}
            aria-describedby={problem?.field === 'name' ? 'wh-name-problem' : undefined}
          />
          {problem?.field === 'name' && (
            <span id="wh-name-problem" role="alert" className={org.fieldError}>
              {problem.text}
            </span>
          )}
        </div>
        <div className={ui.field}>
          <label htmlFor="wh-team">Team</label>
          <select
            id="wh-team"
            className={ui.input}
            value={teamId}
            required
            onChange={(e) => {
              setPickedTeam(e.target.value);
              setBanner(null);
            }}
            aria-describedby="wh-team-hint"
          >
            {teamId === '' && <option value="">Choose a team</option>}
            {teams.map((t) => (
              <option key={t.id} value={t.id}>
                {t.name} ({t.key})
              </option>
            ))}
          </select>
          <span id="wh-team-hint" className={org.hint}>
            The webhook receives only the events of this team. Whoever runs the receiver sees them, whether or
            not they have access to the team. A new URL or a new team drops the deliveries that are waiting.
          </span>
        </div>
        <div className={ui.field}>
          <label htmlFor="wh-url">{editing ? 'New URL' : 'URL'}</label>
          <input
            id="wh-url"
            ref={urlRef}
            className={`${ui.input} ${styles.secret}`}
            type="password"
            autoComplete="off"
            autoCapitalize="none"
            spellCheck={false}
            placeholder="https://hooks.example.com/launchpad"
            value={url}
            disabled={!available}
            onChange={(e) => {
              setUrl(e.target.value);
              setProblem(null);
            }}
            aria-invalid={problem?.field === 'url'}
            aria-describedby={problem?.field === 'url' ? 'wh-url-problem' : 'wh-url-hint'}
          />
          {problem?.field === 'url' ? (
            <span id="wh-url-problem" role="alert" className={org.fieldError}>
              {problem.text}
            </span>
          ) : (
            <span id="wh-url-hint" className={org.hint}>
              {editing
                ? `Leave it empty to keep the stored URL (host ${hook.host}). The URL is a password: it is stored sealed and is never shown again.`
                : 'A public https address. The URL is a password: it is stored sealed and is never shown again. Launchpad shows the signing secret once, after you add the webhook.'}
            </span>
          )}
        </div>
        {editing && (
          <div className={styles.choice}>
            <input
              id="wh-enabled"
              type="checkbox"
              checked={enabled}
              onChange={(e) => {
                setEnabled(e.target.checked);
                setBanner(null);
              }}
              aria-describedby="wh-enabled-hint"
            />
            <label htmlFor="wh-enabled">
              <span>Send events to this webhook</span>
              <span id="wh-enabled-hint" className={styles.choiceHint}>
                Off drops the deliveries that are waiting. The URL and the secret stay stored.
              </span>
            </label>
          </div>
        )}
        <fieldset className={styles.events}>
          <legend>Send these resources</legend>
          {WEBHOOK_RESOURCES.map((r) => (
            <div key={r.value} className={styles.choice}>
              <input
                id={`wh-res-${r.value}`}
                type="checkbox"
                checked={picked.includes(r.value)}
                onChange={(e) => toggle(r.value, e.target.checked)}
                aria-describedby={`wh-res-${r.value}-hint`}
              />
              <label htmlFor={`wh-res-${r.value}`}>
                <span>{r.label}</span>
                <span id={`wh-res-${r.value}-hint`} className={styles.choiceHint}>
                  {r.hint}
                </span>
              </label>
            </div>
          ))}
        </fieldset>
        <fieldset className={styles.events}>
          <legend>Only some events (optional)</legend>
          <span className={org.hint}>
            Tick none to send every event of the resources above. Tick some to send only those.
          </span>
          {narrowingCleared && (
            <span role="status" className={org.hint} data-testid="webhook-narrowing-cleared">
              The events you ticked belong to a resource you unticked. Saving clears the narrowing, so the
              webhook sends every event of the resources that are ticked. Tick the resource again to keep your
              choice.
            </span>
          )}
          {WEBHOOK_EVENT_TYPES.filter((e) => picked.includes(e.resource)).map((e) => (
            <div key={e.value} className={styles.choice}>
              <input
                id={`wh-ev-${e.value}`}
                type="checkbox"
                checked={pickedEvents.includes(e.value)}
                onChange={(ev) => toggleEvent(e.value, ev.target.checked)}
              />
              <label htmlFor={`wh-ev-${e.value}`}>
                <span>{e.label}</span>
              </label>
            </div>
          ))}
        </fieldset>
        <div className={styles.dlgActions}>
          <button type="button" className={`${ui.btn} ${ui.ghost}`} onClick={onClose}>
            Cancel
          </button>
          <button
            type="submit"
            className={`${ui.btn} ${ui.primary}`}
            aria-disabled={busy || !available || undefined}
          >
            {busy ? 'Saving' : editing ? 'Save' : 'Add webhook'}
          </button>
        </div>
      </form>
    </Dialog>
  );
}

/** The signing secret, once. It is held in memory only and dropped when the dialog closes. */
function SecretDialog({ name, value, onClose }: { name: string; value: string; onClose: () => void }) {
  const [copied, setCopied] = useState(false);
  return (
    <Dialog title={`Signing secret for ${name}`} width={520} onClose={onClose}>
      <p role="note">
        Copy this secret now. Launchpad shows it once and cannot show it again. Your receiver uses it to check
        the
        <code> Launchpad-Signature </code>
        header of each delivery.
      </p>
      <p>
        <code data-testid="webhook-secret" style={{ wordBreak: 'break-all' }}>
          {value}
        </code>
      </p>
      <div className={styles.dlgActions}>
        <button
          type="button"
          className={ui.btn}
          onClick={() => {
            void navigator.clipboard?.writeText(value).then(() => setCopied(true));
          }}
        >
          {copied ? 'Copied' : 'Copy secret'}
        </button>
        <button type="button" className={`${ui.btn} ${ui.primary}`} onClick={onClose} data-autofocus>
          I have stored it
        </button>
      </div>
    </Dialog>
  );
}

/** The delivery log: states, counts and status codes. Never a body. A dead or skipped row can be sent again. */
function LogDialog({ hook, onClose }: { hook: Webhook; onClose: () => void }) {
  const [state, setState] = useState('');
  const log = useWebhookDeliveries(hook.id, state);
  const redeliver = useRedeliverWebhook();
  const [problem, setProblem] = useState<string | null>(null);
  const flying = useRef(false);
  const keepProblem = useRef(false);
  const rows = log.data?.pages.flatMap((p) => p.items) ?? [];

  // Fresh data replaces what the banner was about, so it goes (except the refetch of a failure).
  useEffect(() => {
    if (keepProblem.current) keepProblem.current = false;
    else setProblem(null);
  }, [log.dataUpdatedAt]);

  async function again(delivery: string) {
    if (flying.current) return;
    flying.current = true;
    setProblem(null);
    try {
      await redeliver.mutateAsync({ webhook: hook.id, delivery });
    } catch (err) {
      keepProblem.current = true; // the refetch this failure causes must not hide it
      setProblem(webhookErrorText(err, 'redeliver'));
    } finally {
      flying.current = false;
    }
  }

  return (
    <Dialog title={`Deliveries of ${hook.name}`} width={760} onClose={onClose}>
      <div className={ui.field}>
        <label htmlFor="wh-log-state">Show</label>
        <select
          id="wh-log-state"
          className={ui.input}
          value={state}
          onChange={(e) => {
            setState(e.target.value);
            setProblem(null);
          }}
        >
          <option value="">All deliveries</option>
          {DELIVERY_FILTERS.map((x) => (
            <option key={x} value={x}>
              Only {x}
            </option>
          ))}
        </select>
      </div>
      {problem && (
        <p role="alert" className={`${ui.banner} ${ui.errorBanner}`}>
          {problem}
        </p>
      )}
      {log.isPending ? (
        <Spinner label="Loading the delivery log" />
      ) : log.isError ? (
        <p role="alert" className={`${ui.banner} ${ui.errorBanner}`}>
          {webhookErrorText(log.error, 'log')}
        </p>
      ) : rows.length === 0 ? (
        <p>{state === '' ? 'No delivery yet.' : `No ${state} delivery.`}</p>
      ) : (
        <>
          <table aria-label="Deliveries">
            <thead>
              <tr>
                <th scope="col">Time</th>
                <th scope="col">Event</th>
                <th scope="col">State</th>
                <th scope="col">Status</th>
                <th scope="col">Attempts</th>
                <th scope="col">Next try</th>
                <th scope="col">Problem</th>
                <th scope="col">
                  <span className="sr-only">Actions</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {rows.map((d) => (
                <tr key={d.id}>
                  <td>{when(d.createdAt)}</td>
                  <td>{d.eventType}</td>
                  <td>
                    {d.state}
                    {d.skipReason ? ` (${SKIP_WORDS[d.skipReason] ?? d.skipReason})` : ''}
                    {d.redeliveredAt ? ` (sent again ${when(d.redeliveredAt)})` : ''}
                  </td>
                  <td>{d.lastStatus ?? (d.lastError ? 'no answer' : '')}</td>
                  <td>{d.attempts}</td>
                  <td>{d.state === 'pending' ? when(d.nextAttemptAt) : ''}</td>
                  <td>
                    {d.lastError ? (WEBHOOK_WORDS[d.lastError] ?? 'The receiver did not accept it.') : ''}
                  </td>
                  <td>
                    {(d.state === 'dead' || d.state === 'skipped') && (
                      <button
                        type="button"
                        className={ui.btn}
                        aria-label={`Send the ${d.eventType} delivery again (event ${d.eventSeq}, ${when(d.createdAt)})`}
                        aria-disabled={!hook.enabled || redeliver.isPending || undefined}
                        title={hook.enabled ? undefined : 'Switch the webhook on first'}
                        onClick={() => {
                          if (hook.enabled && !redeliver.isPending) void again(d.id);
                        }}
                      >
                        Send again
                      </button>
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
          {log.hasNextPage && (
            <div className={styles.addBar}>
              <button
                type="button"
                className={ui.btn}
                aria-disabled={log.isFetchingNextPage || undefined}
                onClick={() => {
                  if (!log.isFetchingNextPage) void log.fetchNextPage();
                }}
              >
                {log.isFetchingNextPage ? 'Loading…' : 'Load older deliveries'}
              </button>
            </div>
          )}
          <dl aria-label="What the states mean" data-testid="webhook-legend">
            {DELIVERY_STATES.map((x) => (
              <div key={x.state}>
                <dt>
                  <strong>{x.state}</strong>
                </dt>
                <dd>{x.text}</dd>
              </div>
            ))}
          </dl>
        </>
      )}
      <div className={styles.dlgActions}>
        <button type="button" className={`${ui.btn} ${ui.primary}`} onClick={onClose} data-autofocus>
          Close
        </button>
      </div>
    </Dialog>
  );
}
