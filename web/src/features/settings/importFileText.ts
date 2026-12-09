import { ApiError } from '../../api/client';
import { errorMessage } from '../../api/errors';
import type { ImportFileResult } from '../../api/importFile';

export type Preset = 'csv' | 'jira' | 'jira_json';

export const PRESET_NAMES: Record<Preset, string> = {
  csv: 'CSV file',
  jira: 'Jira CSV export',
  jira_json: 'Jira JSON export',
};

/** `value = target` lines (one per line) into a map. A line with no `=` is skipped. */
export function parseMapLines(text: string): Record<string, string> {
  const out: Record<string, string> = {};
  for (const line of text.split('\n')) {
    const i = line.indexOf('=');
    if (i < 1) continue;
    const k = line.slice(0, i).trim();
    const v = line.slice(i + 1).trim();
    if (k && v) out[k] = v;
  }
  return out;
}

export function importFileErrorText(err: unknown): string {
  if (!(err instanceof ApiError)) return errorMessage(err);
  if (err.status === 413) return 'The file is too large. The limit is 10 MiB and 5,000 rows.';
  if (err.status === 403) return 'You need admin access to import a file.';
  if (err.status === 400) return err.message;
  if (err.status === 409) return 'The import check found a difference, so nothing was written. Try again.';
  if (err.status === 0) return 'Could not reach the server. Check your connection and try again.';
  return errorMessage(err);
}

/** Shown when the file gives dates (LAUN-385, decisions-T102 #47, #53). */
export const DATES_WARNING =
  'Imported issues count the import time as recent activity, so a team automation (T80) waits its full time from the import before it closes them.';

/** The lines that tell the admin what a result means, in short sentences. */
export function resultLines(r: ImportFileResult): string[] {
  const out: string[] = [];
  const verb = r.mode === 'import' ? 'Created' : 'Would create';
  if (r.mode === 'verify') {
    out.push(
      r.verify?.ok
        ? `All ${r.verify.expected} external ids are in Launchpad.`
        : `${r.verify?.missing ?? 0} of ${r.verify?.expected ?? 0} external ids are not in Launchpad.`,
    );
    return out;
  }
  out.push(`${verb} ${r.created} issues in ${r.team}. Skipped ${r.skipped} that were imported before.`);
  if (r.updated > 0 || r.unchanged > 0 || r.updateRefused > 0) {
    out.push(
      `Updated ${r.updated} existing issues, ${r.unchanged} had no change, ${r.updateRefused} were left alone (another team or archived).`,
    );
  }
  if (!r.idempotent) out.push('The file has no id column, so a second import would make every issue again.');
  if (r.datesSet > 0) out.push(DATES_WARNING);
  if (r.errors) out.push(`${r.errors} rows were left out (see the list).`);
  return out;
}
