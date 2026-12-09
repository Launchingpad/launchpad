import { useId, useState } from 'react';
import { usePlatformAuditLog, type AuditFilters } from '../../api/audit';
import { EmptyState, SkeletonRows } from '../../ui/States';
import { DateField } from '../../ui/DatePicker';
import ui from '../../styles/ui.module.css';
import { useIsPlatformAdmin } from './access';
import {
  BACKUP_FILTER,
  detailLabel,
  platformActionLabel,
  platformAuditActions,
  platformSubjectLabel,
  whoLabel,
} from './auditText';
import { FixedError } from './FixedError';
import { NoAccess, SettingsCard, SettingsPage, SettingsSection } from './SettingsParts';
import styles from './organisation.module.css';

// LAUN-373 (docs/internal/decisions-T126-audit-followups.md #3). Settings, Platform, Audit log: the install-level
// rows (platform admins, platform settings, move, backups) for platform admins. Read only, no retention form: the
// install rows keep 365 days. A row holds ids and fixed words, never a value.

const none: AuditFilters = { actor: '', action: '', from: '', to: '' };

/** Settings, Platform, Audit log. */
export function PlatformAuditLogPage() {
  const platformAdmin = useIsPlatformAdmin();
  if (!platformAdmin) {
    return (
      <NoAccess
        title="You need platform admin access."
        hint="Only the person who runs this install can open this page."
      />
    );
  }
  return <PlatformAuditLogView />;
}

function PlatformAuditLogView() {
  const [filters, setFilters] = useState<AuditFilters>(none);
  const log = usePlatformAuditLog(filters);
  const ids = [useId(), useId(), useId(), useId()];
  const items = log.data?.pages.flatMap((p) => p.items) ?? [];
  const set = (k: keyof AuditFilters) => (e: { target: { value: string } }) =>
    setFilters((f) => ({ ...f, [k]: e.target.value }));
  const setDay = (k: 'from' | 'to') => (day: string) => setFilters((f) => ({ ...f, [k]: day }));
  const filtered = Object.values(filters).some(Boolean);

  return (
    <SettingsPage
      title="Audit log"
      description="Who changed the install: platform admins, platform settings, move files and backups. A row holds only ids and fixed words, never a name you typed, a secret, an address or a device. Nobody can edit or delete a row. Rows older than 365 days leave. Organisation rows are in each organisation’s own audit log."
      wide
    >
      <SettingsSection title="Log">
        <SettingsCard padded>
          <form className={styles.actions} aria-label="Filters" onSubmit={(e) => e.preventDefault()}>
            <div className={ui.field}>
              <label htmlFor={ids[0]}>Person (username)</label>
              <input id={ids[0]} className={ui.input} value={filters.actor} onChange={set('actor')} />
            </div>
            <div className={ui.field}>
              <label htmlFor={ids[1]}>Action</label>
              <select id={ids[1]} className={ui.input} value={filters.action} onChange={set('action')}>
                <option value="">Any action</option>
                {Object.entries(platformAuditActions).map(([k, label]) => (
                  <option key={k} value={k}>
                    {label}
                  </option>
                ))}
                <option value={BACKUP_FILTER}>Backup changes</option>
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
          </form>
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
              <table aria-label="Platform audit log">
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
                      <td>{platformActionLabel(it.action)}</td>
                      <td>{platformSubjectLabel(it)}</td>
                      <td>{detailLabel(it.detail)}</td>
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
