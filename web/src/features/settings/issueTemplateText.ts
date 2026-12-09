import { ApiError } from '../../api/errors';

// Fixed sentences for Settings, Issue templates (LAUN-255). No server text reaches the screen.
export const NAME_RULE = 'Enter 1 to 100 characters.';
export const NAME_TAKEN = 'A template with this name exists in this scope already. Use another name.';
export const ESTIMATE_RULE = 'Use a whole number from 0 to 1000.';
export const TITLE_RULE = 'Use at most 500 characters.';
export const DESCRIPTION_RULE = 'Use at most 20000 characters.';
export const VALUE_TEXT =
  'One of the chosen values is not available. Set it to "No default" (or untick the label) and try again.';
export const SUBS_TEXT =
  'A sub-issue template must have a title, belong to the org or this team, and list no sub-issue templates itself. A template that is a sub-issue template cannot list any. Use at most 10. Untick the one that does not fit and try again.';
export const LIMIT_TEXT = 'This scope holds 50 templates already. Delete one first.';

export type IssueTemplateField = 'name' | 'title' | 'estimate' | 'description';

/** What a failed save means. `field` puts the sentence under that field; no field means a banner. */
export function saveError(err: unknown, verb: string): { field?: IssueTemplateField; text: string } {
  if (err instanceof ApiError) {
    if (err.status === 409 && err.code === 'conflict') return { field: 'name', text: NAME_TAKEN };
    if (err.status === 400 && err.code === 'validation_failed') {
      const m = err.message.toLowerCase();
      if (m.startsWith('name')) return { field: 'name', text: NAME_RULE };
      if (m.startsWith('title')) return { field: 'title', text: TITLE_RULE };
      if (m.startsWith('estimate')) return { field: 'estimate', text: ESTIMATE_RULE };
      if (m.startsWith('description')) return { field: 'description', text: DESCRIPTION_RULE };
      if (m.includes('at most 50')) return { text: LIMIT_TEXT };
      if (m.includes('sub-issue template')) return { text: SUBS_TEXT };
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
