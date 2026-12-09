import { useState } from 'react';
import { useOrgSlug } from '../../api/org';
import { useTeams } from '../../api/queries';
import { apiBase } from '../../env';
import { SettingsCard } from './SettingsParts';
import styles from './organisation.module.css';
import ui from '../../styles/ui.module.css';

/** The download address of the export (LAUN-324, decisions-T56): a plain GET that the session cookie signs. */
export function exportHref(slug: string, format: 'json' | 'csv', team: string): string {
  const q = new URLSearchParams({ format });
  if (team) q.set('team', team);
  return `${apiBase()}/api/v1/orgs/${encodeURIComponent(slug)}/export?${q.toString()}`;
}

/** Settings, Organisation: download the issues, comments, projects and cycles you can see. */
export function ExportSection() {
  const slug = useOrgSlug();
  const teams = useTeams();
  const [format, setFormat] = useState<'json' | 'csv'>('json');
  const [team, setTeam] = useState('');
  return (
    <SettingsCard padded>
      <div className={ui.field}>
        <label htmlFor="export-format">Format</label>
        <select
          id="export-format"
          className={ui.select}
          value={format}
          onChange={(e) => setFormat(e.target.value === 'csv' ? 'csv' : 'json')}
          aria-describedby="export-format-hint"
        >
          <option value="json">JSON (one file)</option>
          <option value="csv">CSV (a zip with one file for each kind)</option>
        </select>
        <span id="export-format-hint" className={styles.hint}>
          The file holds issues, comments, projects and cycles. It has no email addresses and no attachments.
        </span>
      </div>
      <div className={ui.field}>
        <label htmlFor="export-team">Team</label>
        <select id="export-team" className={ui.select} value={team} onChange={(e) => setTeam(e.target.value)}>
          <option value="">All teams you can see</option>
          {(teams.data ?? []).map((t) => (
            <option key={t.id} value={t.key}>
              {t.key} {t.name}
            </option>
          ))}
        </select>
      </div>
      <div className={styles.actions}>
        <a
          className={`${ui.btn} ${ui.primary}`}
          href={exportHref(slug, format, team)}
          download
          rel="noopener"
        >
          Download export
        </a>
      </div>
    </SettingsCard>
  );
}
