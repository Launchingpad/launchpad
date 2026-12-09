import { ApiError } from '../../api/errors';

// Fixed sentences for Settings, Project templates (LAUN-278). No server text reaches the screen.
export const NAME_RULE = 'Enter 1 to 100 characters.';
export const NAME_TAKEN = 'A template with this name exists in this scope already. Use another name.';
export const OFFSET_RULE = 'Use a whole number of days from 0 to 3650.';
export const ESTIMATE_RULE = 'Use a whole number of points from 0 to 1000.';
export const ORDER_RULE = 'The target cannot be before the start.';
export const TITLE_RULE = 'Enter a title of 1 to 500 characters.';
export const MS_NAME_RULE = 'Name this milestone or remove it.';
export const TEAM_IN_USE = 'A preset issue uses a team you removed. Move or remove that issue first.';
export const VALUE_TEXT =
  'One of the chosen values is not available. Choose it again, or remove it, and try again.';
export const LIMIT_TEXT = 'This template or scope is at its limit. Remove something, or delete a template.';

export type ProjectTemplateField = 'name' | 'start' | 'target';

/** What a failed save means. `field` puts the sentence under that field; no field means a banner. */
export function saveError(err: unknown, verb: string): { field?: ProjectTemplateField; text: string } {
  if (err instanceof ApiError) {
    if (err.status === 409 && err.code === 'conflict') return { field: 'name', text: NAME_TAKEN };
    if (err.status === 400 && err.code === 'validation_failed') {
      const m = err.message.toLowerCase();
      if (m.startsWith('name')) return { field: 'name', text: NAME_RULE };
      if (m.includes('at most')) return { text: LIMIT_TEXT };
      return { text: VALUE_TEXT };
    }
  }
  return { text: actionText(err, `${verb} the template`) };
}

/** Banner text for a failed action. */
export function actionText(err: unknown, what: string): string {
  if (err instanceof ApiError) {
    if (err.status === 403) return `You need admin access to ${what}.`;
    if (err.status === 0) return 'Could not reach the server. Check your connection and try again.';
    if (err.status === 429) return 'Too many requests. Wait a moment and try again.';
    if (err.status === 404) return 'This template is gone. Close this window and reload the page.';
  }
  return `Could not ${what}. Try again.`;
}

/** "3 milestones, 5 issues": what a template makes besides the project. */
export function templateSummary(t: {
  milestones: unknown[];
  issues: { subIssues?: unknown[] | null }[];
}): string {
  const issues = t.issues.reduce((n, i) => n + 1 + (i.subIssues?.length ?? 0), 0);
  const m = `${t.milestones.length} ${t.milestones.length === 1 ? 'milestone' : 'milestones'}`;
  const i = `${issues} ${issues === 1 ? 'issue' : 'issues'}`;
  return `${m}, ${i}`;
}

/** An offset field: '' is none; else a whole number of days 0 to 3650. null when it is wrong. */
export function parseOffset(v: string): number | null | undefined {
  const t = v.trim();
  if (t === '') return undefined;
  if (!/^\d{1,4}$/.test(t)) return null;
  const n = Number(t);
  return n <= 3650 ? n : null;
}
