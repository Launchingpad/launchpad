import { useMemo, useRef, useState, type FormEvent } from 'react';
import { useImportFile, type ImportFileOptions, type ImportFileResult } from '../../api/importFile';
import { useTeams } from '../../api/queries';
import ui from '../../styles/ui.module.css';
import { ErrorLine, useAct } from './ImportParts';
import styles from './import.module.css';
import settings from './settings.module.css';
import { SettingsCard, SettingsPage } from './SettingsParts';
import { importFileErrorText, parseMapLines, PRESET_NAMES, resultLines, type Preset } from './importFileText';

/**
 * Settings, Import from a file (LAUN-320, decisions-T102). One form: the file, its format, the team and the
 * maps. Preview runs the real import and rolls it back. Import is on only after a preview of the SAME file
 * and settings. The file is read by the server; the page keeps no copy of its content.
 */
export function ImportFilePage() {
  const run = useImportFile();
  const teams = useTeams();
  const fileRef = useRef<HTMLInputElement>(null);
  const [preset, setPreset] = useState<Preset>('csv');
  const [team, setTeam] = useState('');
  const [source, setSource] = useState('');
  const [stateMap, setStateMap] = useState('');
  const [userMap, setUserMap] = useState('');
  const [columns, setColumns] = useState('');
  const [createLabels, setCreateLabels] = useState(false);
  const [updateExisting, setUpdateExisting] = useState(false);
  const [dateFormat, setDateFormat] = useState<'auto' | 'dmy' | 'mdy'>('auto');
  const [estimateField, setEstimateField] = useState('');
  const [epicField, setEpicField] = useState('');
  const [file, setFile] = useState<File | null>(null);
  const [result, setResult] = useState<ImportFileResult | null>(null);
  const [previewed, setPreviewed] = useState<string | null>(null);
  const { busy, error, act, clear } = useAct();

  const teamKey = team || teams.data?.[0]?.key || '';
  // What a preview covers. Any change to it turns Import off again.
  const signature = useMemo(
    () =>
      JSON.stringify([
        preset,
        teamKey,
        source,
        stateMap,
        userMap,
        columns,
        createLabels,
        updateExisting,
        dateFormat,
        estimateField,
        epicField,
        file?.name,
        file?.size,
        file?.lastModified,
      ]),
    [
      preset,
      teamKey,
      source,
      stateMap,
      userMap,
      columns,
      createLabels,
      updateExisting,
      dateFormat,
      estimateField,
      epicField,
      file,
    ],
  );

  function options(mode: ImportFileOptions['mode']): ImportFileOptions {
    const o: ImportFileOptions = { team: teamKey, mode, preset, createLabels, updateExisting, dateFormat };
    if (source.trim()) o.source = source.trim();
    if (preset === 'jira_json' && (estimateField.trim() || epicField.trim())) {
      o.jiraFields = {};
      if (estimateField.trim()) o.jiraFields.estimate = estimateField.trim();
      if (epicField.trim()) o.jiraFields.epic = epicField.trim();
    }
    const sm = parseMapLines(stateMap);
    const um = parseMapLines(userMap);
    const cm = parseMapLines(columns);
    if (Object.keys(sm).length) o.stateMap = sm;
    if (Object.keys(um).length) o.userMap = um;
    if (Object.keys(cm).length) o.columns = cm;
    return o;
  }

  async function go(mode: ImportFileOptions['mode']) {
    if (!file || !teamKey) return;
    setResult(null);
    const ok = await act(async () => {
      const r = await run(options(mode), file);
      setResult(r);
      if (mode === 'dry_run') setPreviewed(signature);
      if (mode === 'import') setPreviewed(null);
    }, importFileErrorText);
    if (!ok) setPreviewed(null);
  }

  function submit(e: FormEvent) {
    e.preventDefault();
    void go('dry_run');
  }

  const canImport = !busy && !!file && previewed === signature;
  const lines = result ? resultLines(result) : [];

  return (
    <SettingsPage
      title="Import from a file"
      description="Add issues from a CSV file or a Jira export. Launchpad reads the file and keeps no copy. It makes no users and sends no mail."
      wide
    >
      <SettingsCard padded>
        <form className={styles.block} onSubmit={submit} noValidate>
          <div className={ui.field}>
            <label htmlFor="if-preset">Format</label>
            <select
              id="if-preset"
              className={ui.select}
              value={preset}
              onChange={(e) => setPreset(e.target.value as Preset)}
            >
              {(Object.keys(PRESET_NAMES) as Preset[]).map((p) => (
                <option key={p} value={p}>
                  {PRESET_NAMES[p]}
                </option>
              ))}
            </select>
          </div>
          <div className={ui.field}>
            <label htmlFor="if-team">Team</label>
            <select
              id="if-team"
              className={ui.select}
              value={teamKey}
              onChange={(e) => setTeam(e.target.value)}
            >
              {(teams.data ?? []).map((t) => (
                <option key={t.id} value={t.key}>
                  {t.key} {t.name}
                </option>
              ))}
            </select>
          </div>
          <div className={ui.field}>
            <label htmlFor="if-file">File</label>
            <input
              id="if-file"
              ref={fileRef}
              type="file"
              className={ui.input}
              accept=".csv,.json,text/csv,application/json,text/plain"
              onChange={(e) => {
                setFile(e.target.files?.[0] ?? null);
                setResult(null);
                clear();
              }}
            />
            <span className={ui.hint}>
              UTF-8 text, at most 10 MiB and 5,000 rows. A header row is required, with a Title or Summary
              column. Add an ID column (for Jira, the Issue key) and a second import skips the issues it made
              before.
            </span>
          </div>
          <details>
            <summary>Maps and options</summary>
            <div className={ui.field}>
              <label htmlFor="if-source">Source name</label>
              <input
                id="if-source"
                className={ui.input}
                value={source}
                maxLength={32}
                placeholder={preset === 'csv' ? 'csv' : 'jira'}
                onChange={(e) => setSource(e.target.value)}
              />
              <span className={ui.hint}>
                Ids are remembered under this name. Use another name for another system.
              </span>
            </div>
            <div className={ui.field}>
              <label htmlFor="if-states">Status map</label>
              <textarea
                id="if-states"
                className={ui.input}
                rows={3}
                value={stateMap}
                placeholder="On Hold = Backlog"
                onChange={(e) => setStateMap(e.target.value)}
              />
              <span className={ui.hint}>
                One line for each: the status in the file, an equals sign, a state of the team.
              </span>
            </div>
            <div className={ui.field}>
              <label htmlFor="if-users">Person map</label>
              <textarea
                id="if-users"
                className={ui.input}
                rows={3}
                value={userMap}
                placeholder="Jane Doe = jane"
                onChange={(e) => setUserMap(e.target.value)}
              />
              <span className={ui.hint}>
                The assignee in the file, an equals sign, a username. Without a match the issue has no
                assignee.
              </span>
            </div>
            <div className={ui.field}>
              <label htmlFor="if-columns">Column map</label>
              <textarea
                id="if-columns"
                className={ui.input}
                rows={3}
                value={columns}
                placeholder="title = Name of the task"
                onChange={(e) => setColumns(e.target.value)}
              />
              <span className={ui.hint}>
                Only if the headers are not found by themselves. Fields: externalId, title, description,
                state, assignee, labels, priority, parent, dueDate, estimate, createdAt, updatedAt, comment.
              </span>
            </div>
            <div className={ui.field}>
              <label htmlFor="imp-datefmt">Numeric dates</label>
              <select
                id="imp-datefmt"
                className={ui.select}
                value={dateFormat}
                onChange={(e) => setDateFormat(e.target.value as 'auto' | 'dmy' | 'mdy')}
              >
                <option value="auto">Only dates that cannot be mixed up (2024-03-04, 12/Mar/24)</option>
                <option value="dmy">Day first (03/04/2024 is 3 April)</option>
                <option value="mdy">Month first (03/04/2024 is 4 March)</option>
              </select>
              <span className={ui.hint}>
                Used for due, created, updated and comment dates. A date in the future is not used. A team
                automation (T80) counts the import time as the last activity of these issues.
              </span>
            </div>
            {preset === 'jira_json' && (
              <div className={ui.field}>
                <label htmlFor="imp-estfield">Jira custom fields (optional)</label>
                <input
                  id="imp-estfield"
                  value={estimateField}
                  placeholder="Story points: customfield_10016"
                  onChange={(e) => setEstimateField(e.target.value)}
                />
                <input
                  aria-label="Epic link field"
                  value={epicField}
                  placeholder="Epic link: customfield_10014"
                  onChange={(e) => setEpicField(e.target.value)}
                />
              </div>
            )}
            <label className={settings.actions}>
              <input
                type="checkbox"
                checked={createLabels}
                onChange={(e) => setCreateLabels(e.target.checked)}
              />{' '}
              Make labels that do not exist yet
            </label>
            <label className={settings.actions}>
              <input
                type="checkbox"
                checked={updateExisting}
                onChange={(e) => setUpdateExisting(e.target.checked)}
              />{' '}
              Update issues made by an earlier import (only the cells the file fills in; labels are added,
              never removed)
            </label>
          </details>
          <div className={settings.actions}>
            <button type="submit" className={`${ui.btn} ${ui.ghost}`} disabled={busy || !file || !teamKey}>
              {busy ? 'Working...' : 'Preview'}
            </button>
            <button
              type="button"
              className={`${ui.btn} ${ui.primary}`}
              disabled={!canImport}
              onClick={() => void go('import')}
            >
              Import
            </button>
            <button
              type="button"
              className={`${ui.btn} ${ui.ghost}`}
              disabled={busy || !file || !teamKey}
              onClick={() => void go('verify')}
            >
              Verify
            </button>
          </div>
          {result && result.mode === 'dry_run' && !result.idempotent && (
            <p role="alert" className={`${ui.banner} ${ui.errorBanner}`} data-testid="no-id-warning">
              This file has no ID column. If you import it twice, every issue is made twice. If the page loses
              its connection during the import, check the team before you try again.
            </p>
          )}
          <span className={ui.hint}>
            Import cannot be undone. A second import never changes issues the first one made. Issue dates are
            the import date, and a Done issue gets the import time as its completed time. Each issue with an
            ID ends its description with a line "Imported from the source and the ID".
          </span>
          <span className={ui.hint}>
            Preview is the real import, rolled back. Import turns on after a preview of the same file and
            settings. Issues are added at the top of their column with new numbers; nobody is notified.
          </span>
          <ErrorLine text={error} />
        </form>
      </SettingsCard>
      {result && <ResultCard result={result} lines={lines} />}
    </SettingsPage>
  );
}

function ResultCard({ result, lines }: { result: ImportFileResult; lines: string[] }) {
  const r = result;
  const lists: Array<[string, { count: number; values: string[] }, string]> = [
    [
      'People with no match',
      r.unmatchedAssignees,
      'Those issues have no assignee. Add them to the person map.',
    ],
    [
      'Statuses with no match',
      r.unmatchedStates,
      'Those issues use the default state. Add them to the status map.',
    ],
    ['Labels that do not exist', r.missingLabels, 'Tick "Make labels" to create them.'],
  ];
  return (
    <SettingsCard padded>
      <div className={styles.block} data-testid="file-result" aria-live="polite">
        <h2 className={settings.subtitle}>
          {r.mode === 'dry_run' ? 'Preview' : r.mode === 'import' ? 'Imported' : 'Verify'}
        </h2>
        {r.committed && <p className={`${ui.banner}`}>The issues are saved.</p>}
        {lines.map((l) => (
          <p key={l}>{l}</p>
        ))}
        {r.mode !== 'verify' && (
          <ul>
            <li>
              Assigned: {r.assigned}. With labels: {r.labelled}. Parents set: {r.parentsSet}.
            </li>
            {r.parentsUnresolved > 0 && (
              <li>{r.parentsUnresolved} parents are not in the file or in Launchpad.</li>
            )}
            {r.parentsDropped > 0 && (
              <li>{r.parentsDropped} parents were dropped (a loop or the issue itself).</li>
            )}
            {r.priorityUnknown > 0 && (
              <li>{r.priorityUnknown} priorities were not known and are set to none.</li>
            )}
            {r.dueDateInvalid > 0 && <li>{r.dueDateInvalid} due dates could not be read.</li>}
            {r.labelsCreated > 0 && <li>{r.labelsCreated} labels were made.</li>}
            {r.altIdsSkipped > 0 && (
              <li>{r.altIdsSkipped} alternate ids were left out because they clash with another ID.</li>
            )}
            {r.estimateInvalid > 0 && <li>{r.estimateInvalid} estimates could not be read.</li>}
            {r.titlesCut > 0 && <li>{r.titlesCut} titles were cut to 500 characters.</li>}
            {r.commentsCreated > 0 && <li>{r.commentsCreated} comments added.</li>}
            {r.commentsDropped > 0 && <li>{r.commentsDropped} comments were over the limit and left out.</li>}
            {r.datesInvalid > 0 && (
              <li>{r.datesInvalid} dates could not be read or are in the future: the import time is used.</li>
            )}
            {r.descriptionsCut > 0 && <li>{r.descriptionsCut} descriptions were cut to the size limit.</li>}
          </ul>
        )}
        {r.mode !== 'verify' &&
          lists.map(([title, u, hint]) =>
            u.count > 0 ? (
              <div key={title}>
                <h3>
                  {title}: {u.count}
                </h3>
                <p className={ui.hint}>{hint}</p>
                <p>{u.values.join(', ')}</p>
              </div>
            ) : null,
          )}
        {r.mode !== 'verify' && r.states.length > 0 && (
          <div>
            <h3>Statuses</h3>
            <ul>
              {r.states.map((s) => (
                <li key={s.value}>
                  {s.value} goes to {s.state} ({s.how}, {s.rows} rows)
                </li>
              ))}
            </ul>
          </div>
        )}
        {r.rowErrors.length > 0 && (
          <div>
            <h3>Rows left out: {r.errors}</h3>
            <ul>
              {r.rowErrors.map((e) => (
                <li key={`${e.line}-${e.reason}`}>
                  Line {e.line}: {e.reason}
                </li>
              ))}
            </ul>
          </div>
        )}
        {r.verify && !r.verify.ok && r.verify.missingLines.length > 0 && (
          <p>Missing at lines: {r.verify.missingLines.join(', ')}</p>
        )}
        <p className={ui.hint}>Lists show at most the first 50 values.</p>
        <p className={ui.hint}>
          Columns used: {r.columnsUsed.join(', ') || 'none'}. Ignored: {r.columnsIgnored.join(', ') || 'none'}
          .
        </p>
      </div>
    </SettingsCard>
  );
}
