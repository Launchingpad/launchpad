import { ApiError } from '../../api/errors';

// LAUN-298 (decisions-T88). Fixed sentences for the Profile page and the old-address page. No server text
// reaches the screen. The request answer never says whether an address is taken, and neither do these texts.

const NET = 'Could not reach the server. Check your connection and try again.';
const LIMIT = 'Too many requests. Wait a while and try again.';

export const EMAIL_RE = /^[^\s@]+@[^\s@]+\.[^\s@]+$/;

export function loadText(err: unknown): string {
  if (err instanceof ApiError) {
    if (err.status === 0) return NET;
    if (err.status === 403)
      return 'Changing the login email needs a login session, not a token or an agent account.';
    if (err.status === 429) return LIMIT;
  }
  return 'Could not load the change. Try again.';
}

/** A failed request. A taken address is NOT an error here: the server answers the same for every address. */
export function requestText(err: unknown): string {
  if (err instanceof ApiError) {
    if (err.status === 0) return NET;
    if (err.status === 400) return 'Enter a valid email address.';
    if (err.status === 403) return 'You need a login session to change the login email.';
    if (err.status === 409) return 'Log in once with an emailed code before you change the login email.';
    if (err.status === 429) return LIMIT;
    if (err.status === 503) return 'This server cannot send email now, so it cannot change the login email.';
  }
  return 'Could not start the change. Try again.';
}

export function confirmText(err: unknown): string {
  if (err instanceof ApiError) {
    if (err.status === 0) return NET;
    if (err.status === 400) return 'The code has six digits.';
    if (err.status === 401)
      return 'The code is wrong, expired or already used. Check it, or start the change again.';
    if (err.status === 429) return LIMIT;
    if (err.status === 503) return 'This server cannot send email now.';
  }
  return 'Could not confirm the code. Try again.';
}

export function leaveText(err: unknown): string {
  if (err instanceof ApiError) {
    if (err.status === 0) return NET;
    if (err.status === 403) return 'You need a login session to leave an organization, not a token.';
    if (err.status === 404) return 'You are not a member of this organization any more. Reload the page.';
    // The server's 409 texts are fixed and name nobody: the last admin, the only org (ask an admin to remove you), the last platform admin.
    if (err.status === 409) return err.message;
    if (err.status === 429) return LIMIT;
  }
  return 'Could not leave the organization. Try again.';
}

export function decideErrorText(err: unknown): 'bad' | 'limited' | 'retry' {
  if (err instanceof ApiError) {
    if (err.status === 401 || err.status === 400 || err.status === 415) return 'bad';
    if (err.status === 429) return 'limited';
  }
  return 'retry';
}
