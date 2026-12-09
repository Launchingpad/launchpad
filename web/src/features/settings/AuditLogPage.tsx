import { useId, useState, type FormEvent } from 'react';
import {
  AUDIT_EXPORT_MAX,
  downloadAuditCsv,
  useAuditLog,
  useAuditSettings,
  useSaveAuditSettings,
  type AuditFilters,
} from '../../api/audit';
import { useOrgSlug } from '../../api/org';
import { useMembers, useTeams } from '../../api/queries';
import { Dialog } from '../../ui/Dialog';
import { EmptyState, SkeletonRows } from '../../ui/States';
import { DateField } from '../../ui/DatePicker';
import ui from '../../styles/ui.module.css';
import {
  actionLabel,
  isLegacyLeave,
  auditActions,
  auditCsvText,
  auditSaveText,
  detailLabel,
  pendingText,
  subjectLabel,
  whoLabel,
  RETENTION_MAX,
  RETENTION_MIN,
} from './auditText';
import { FixedError } from './FixedError';
import { SettingsCard, SettingsPage, SettingsSection } from './SettingsParts';
import styles from './organisation.module.css';

// LAUN-321 (docs/internal/decisions-T89-audit-log.md). Settings, Audit log, for org admins. Read only: there is no
// edit or delete. A row says who did what, to which kind of object, and when. It never shows a value.

const none: AuditFilters = { actor: '', action: '', from: '', to: '' };

function RetentionForm() {
  const settings = useAuditSettings();
  const save = useSaveAuditSettings();
  const id = useId();
  const [draft, setDraft] = useState<string | null>(null);
  const [note, setNote] = useState('');
  const [error, setError] = useState('');
  const [confirming, setConfirming] = useState(false);
  if (settings.isPending) return <SkeletonRows n={1} />;
  if (settings.isError)
    return (
      <FixedError
        title="Could not load the retention"
        error={settings.error}
        onRetry={() => void settings.refetch()}
      />
    );
  const value = draft ?? String(settings.data.retentionDays);
  const days = Number(value);
  const valid = /^\d+$/.test(value) && days >= RETENTION_MIN && days <= RETENTION_MAX;

  const lower = valid && days < settings.data.retentionDays;
  const pending = settings.data.pendingDays;
  const pendingAt = settings.data.pendingEffectiveAt;

  async function doSave() {
    setNote('');
    setError('');
    setConfirming(false);
    try {
      await save.mutateAsync(days);
      setDraft(null);
      setNote(lower ? 'Saved. The shorter time starts in 7 days.' : 'Saved.');
    } catch (err) {
      setError(auditSaveText(err));
    }
  }

  // A shorter retention deletes rows, so it asks first and then waits 7 days (decisions-T89 #15).
  function onSubmit(e: FormEvent) {
    e.preventDefault();
    if (lower) setConfirming(true);
    else void doSave();
  }

  return (
    <form onSubmit={onSubmit} aria-label="Retention">
      <div className={ui.field}>
        <label htmlFor={id}>Keep rows for (days)</label>
        <input
          id={id}
          className={ui.input}
          inputMode="numeric"
          value={value}
          onChange={(e) => setDraft(e.target.value)}
          aria-describedby={`${id}-hint`}
        />
        <div id={`${id}-hint`} className={styles.hint}>
          {RETENTION_MIN} to {RETENTION_MAX} days. An older row is deleted and is no longer shown. A longer
          time starts at once. A shorter time starts after 7 days.
        </div>
      </div>
      {pending != null && pendingAt != null && (
        <p role="status" className={styles.ok}>
          {pendingText(pending, pendingAt)}
        </p>
      )}
      <div className={styles.actions}>
        <button type="submit" className={ui.btn} disabled={!valid || save.isPending || draft === null}>
          Save
        </button>
        <span role="status" className={styles.ok}>
          {note}
        </span>
      </div>
      {error && (
        <p role="alert" className={styles.problem}>
          {error}
        </p>
      )}
      {confirming && (
        <Dialog title="Keep rows for a shorter time?" width={460} onClose={() => setConfirming(false)}>
          <p>
            Rows older than {days} days will be deleted for good, 7 days from now. Until then the current{' '}
            {settings.data.retentionDays} days stay in force. A change of this kind is recorded in the log.
          </p>
          <div className={styles.actions}>
            <button
              type="button"
              className={`${ui.btn} ${ui.ghost}`}
              onClick={() => setConfirming(false)}
              data-autofocus
            >
              Cancel
            </button>
            <button type="button" className={`${ui.btn} ${ui.danger}`} onClick={() => void doSave()}>
              Shorten after 7 days
            </button>
          </div>
        </Dialog>
      )}
    </form>
  );
}

/** Settings, Audit log (LAUN-321). */
export function AuditLogPage() {
  const [filters, setFilters] = useState<AuditFilters>(none);
  const log = useAuditLog(filters);
  const org = useOrgSlug();
  const [csvBusy, setCsvBusy] = useState(false);
  const [csvError, setCsvError] = useState('');
  const members = useMembers();
  const teams = useTeams();
  const people = new Map((members.data ?? []).map((m) => [m.id, m.name] as const));
  const teamNames = new Map((teams.data ?? []).map((t) => [t.id, `${t.name} (${t.key})`] as const));
  const ids = [useId(), useId(), useId(), useId()];
  const items = log.data?.pages.flatMap((p) => p.items) ?? [];
  const set = (k: keyof AuditFilters) => (e: { target: { value: string } }) =>
    setFilters((f) => ({ ...f, [k]: e.target.value }));
  const setDay = (k: 'from' | 'to') => (day: string) => setFilters((f) => ({ ...f, [k]: day }));
  const filtered = Object.values(filters).some(Boolean);

  async function onCsv() {
    setCsvError('');
    setCsvBusy(true);
    try {
      await downloadAuditCsv(org, filters);
    } catch (err) {
      setCsvError(auditCsvText(err));
    } finally {
      setCsvBusy(false);
    }
  }

  return (
    <SettingsPage
      title="Audit log"
      description="Who did what in this organisation: sign-ins, tokens, invites, members, access and settings. A row holds only ids and fixed words, never a name you typed, a secret, an address or a device. Nobody can edit or delete a row; old rows leave when the retention ends."
      wide
    >
      <SettingsSection title="Retention">
        <SettingsCard padded>
          <RetentionForm />
        </SettingsCard>
      </SettingsSection>
      <SettingsSection title="Log">
        <SettingsCard padded>
          <form className={styles.actions} aria-label="Filters" onSubmit={(e) => e.preventDefault()}>
            <div className={ui.field}>
              <label htmlFor={ids[0]}>Person</label>
              <select id={ids[0]} className={ui.input} value={filters.actor} onChange={set('actor')}>
                <option value="">Anyone</option>
                {(members.data ?? []).map((m) => (
                  <option key={m.id} value={m.id}>
                    {m.name}
                  </option>
                ))}
              </select>
            </div>
            <div className={ui.field}>
              <label htmlFor={ids[1]}>Action</label>
              <select id={ids[1]} className={ui.input} value={filters.action} onChange={set('action')}>
                <option value="">Any action</option>
                {Object.entries(auditActions).map(([k, label]) => (
                  <option key={k} value={k}>
                    {label}
                  </option>
                ))}
              </select>
            </div>
            <div className={ui.field}>
              <label htmlFor={ids[2]}>From</label>
              <DateField
                id={ids[2]!}
                name="From date"
                className={ui.input}
                value={filters.from}
                onChange={setDay('from')}
              />
            </div>
            <div className={ui.field}>
              <label htmlFor={ids[3]}>To</label>
              <DateField
                id={ids[3]!}
                name="To date"
                className={ui.input}
                value={filters.to}
                onChange={setDay('to')}
              />
            </div>
            {filtered && (
              <button type="button" className={ui.btn} onClick={() => setFilters(none)}>
                Clear filters
              </button>
            )}
            {/* LAUN-373: the rows the filters pick, as a CSV file. */}
            <div className={ui.field}>
              <button type="button" className={ui.btn} disabled={csvBusy} onClick={() => void onCsv()}>
                {csvBusy ? 'Preparing' : 'Download CSV'}
              </button>
              <span className={styles.hint}>Newest {AUDIT_EXPORT_MAX.toLocaleString('en-US')} rows</span>
            </div>
          </form>
          {csvError && (
            <p role="alert" className={styles.problem}>
              {csvError}
            </p>
          )}
          {log.isPending ? (
            <SkeletonRows n={4} />
          ) : log.isError ? (
            <FixedError
              title="Could not load the audit log"
              error={log.error}
              onRetry={() => void log.refetch()}
            />
          ) : items.length === 0 ? (
            <EmptyState title={filtered ? 'No rows match these filters' : 'Nothing is recorded yet'} />
          ) : (
            <>
              <table aria-label="Audit log">
                <thead>
                  <tr>
                    <th scope="col">When</th>
                    <th scope="col">Who</th>
                    <th scope="col">Action</th>
                    <th scope="col">About</th>
                    <th scope="col">Detail</th>
                  </tr>
                </thead>
                <tbody>
                  {items.map((it) => (
                    <tr key={it.id}>
                      <td>
                        <time dateTime={it.at}>{new Date(it.at).toLocaleString()}</time>
                      </td>
                      <td>{whoLabel(it)}</td>
                      <td>{actionLabel(it.action, it.detail)}</td>
                      <td>{subjectLabel(it, people, teamNames)}</td>
                      <td>{isLegacyLeave(it.action, it.detail) ? '' : detailLabel(it.detail)}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
              {log.hasNextPage && (
                <button
                  type="button"
                  className={ui.btn}
                  disabled={log.isFetchingNextPage}
                  onClick={() => void log.fetchNextPage()}
                >
                  {log.isFetchingNextPage ? 'Loading' : 'Load more'}
                </button>
              )}
            </>
          )}
        </SettingsCard>
      </SettingsSection>
    </SettingsPage>
  );
}
