import { ApiError } from '../../api/errors';

/** The resource types a webhook may deliver, in the order the server lists them (decisions-T90 #11). */
export const WEBHOOK_RESOURCES = [
  { value: 'issue', label: 'Issues', hint: 'Created, updated, deleted.' },
  { value: 'comment', label: 'Comments', hint: 'Created, edited, deleted.' },
  { value: 'relation', label: 'Relations', hint: 'Only between issues of this team alone.' },
  { value: 'attachment', label: 'Attachments', hint: 'Added or removed.' },
  { value: 'reaction', label: 'Reactions', hint: 'An emoji added or removed.' },
  { value: 'project', label: 'Projects', hint: 'Projects linked to this team, and update reminders.' },
  { value: 'project_update', label: 'Project updates', hint: 'A new project update.' },
  { value: 'milestone', label: 'Milestones', hint: 'Created or changed.' },
  { value: 'document', label: 'Documents', hint: 'Created or changed.' },
  { value: 'cycle', label: 'Cycles', hint: 'Created, updated, completed, deleted.' },
] as const;

/**
 * The event types a webhook may be narrowed to (decisions-T124 #3), by resource, in the order the server
 * stores them. A webhook with none ticked gets every event of its resources.
 */
export const WEBHOOK_EVENT_TYPES: { value: string; resource: string; label: string }[] = [
  { value: 'issue.created', resource: 'issue', label: 'Issue created' },
  { value: 'issue.updated', resource: 'issue', label: 'Issue updated' },
  { value: 'issue.deleted', resource: 'issue', label: 'Issue deleted' },
  { value: 'issue.moved', resource: 'issue', label: 'Issue moved to another team' },
  { value: 'comment.created', resource: 'comment', label: 'Comment created' },
  { value: 'comment.updated', resource: 'comment', label: 'Comment edited' },
  { value: 'comment.deleted', resource: 'comment', label: 'Comment deleted' },
  { value: 'relation.created', resource: 'relation', label: 'Relation created' },
  { value: 'relation.deleted', resource: 'relation', label: 'Relation deleted' },
  { value: 'attachment.created', resource: 'attachment', label: 'Attachment added' },
  { value: 'attachment.deleted', resource: 'attachment', label: 'Attachment removed' },
  { value: 'reaction.added', resource: 'reaction', label: 'Reaction added' },
  { value: 'reaction.removed', resource: 'reaction', label: 'Reaction removed' },
  { value: 'project.created', resource: 'project', label: 'Project created' },
  { value: 'project.updated', resource: 'project', label: 'Project updated' },
  { value: 'project.deleted', resource: 'project', label: 'Project deleted' },
  { value: 'project.update_due', resource: 'project', label: 'Project update due' },
  { value: 'project.member_added', resource: 'project', label: 'Project member added' },
  { value: 'project.member_removed', resource: 'project', label: 'Project member removed' },
  { value: 'project_update.created', resource: 'project_update', label: 'Project update posted' },
  { value: 'project_update.updated', resource: 'project_update', label: 'Project update edited' },
  { value: 'project_update.deleted', resource: 'project_update', label: 'Project update deleted' },
  { value: 'milestone.created', resource: 'milestone', label: 'Milestone created' },
  { value: 'milestone.updated', resource: 'milestone', label: 'Milestone updated' },
  { value: 'milestone.deleted', resource: 'milestone', label: 'Milestone deleted' },
  { value: 'milestone.converted', resource: 'milestone', label: 'Milestone converted to a project' },
  { value: 'document.created', resource: 'document', label: 'Document created' },
  { value: 'document.updated', resource: 'document', label: 'Document updated' },
  { value: 'cycle.created', resource: 'cycle', label: 'Cycle created' },
  { value: 'cycle.updated', resource: 'cycle', label: 'Cycle updated' },
  { value: 'cycle.completed', resource: 'cycle', label: 'Cycle completed' },
  { value: 'cycle.deleted', resource: 'cycle', label: 'Cycle deleted' },
];

/** The delivery states the log can be filtered by, as the server names them. */
export const DELIVERY_FILTERS = ['pending', 'sending', 'sent', 'skipped', 'dead'] as const;

/** How many dead deliveries in a row switch a webhook off (decisions-T124 #5). */
export const WEBHOOK_AUTO_DISABLE_AFTER = 10;

export const WEBHOOK_LIMIT_FALLBACK = 10;
export const WEBHOOK_MAX_NAME = 40;

/** What a failed delivery means, by the fixed word the server stores. No receiver text reaches the screen. */
export const WEBHOOK_WORDS: Record<string, string> = {
  chat_rejected: 'The receiver refused the delivery (a 4xx answer). Check the receiver.',
  chat_gone: 'The receiver answered 410 Gone. Replace the URL.',
  chat_rate_limited: 'The receiver asked us to slow down. Deliveries are retried later.',
  chat_unavailable: 'The receiver had a problem (a 5xx or 404 answer). Deliveries are retried later.',
  chat_unreachable: 'The server could not reach the receiver.',
  chat_blocked: 'The server refused to connect to this address.',
  chat_redirect: 'The receiver answered with a redirect, which the server does not follow.',
  chat_unreadable:
    'The stored URL or secret cannot be opened with this server key. Enter the URL again and rotate the secret.',
};

export const SKIP_WORDS: Record<string, string> = {
  disabled: 'webhook was off',
  not_selected: 'resource not ticked',
  unreadable: 'stored data unreadable',
  rate_cap: 'hourly cap',
  expired: 'older than 24 hours',
  gone: 'team archived or event removed',
};

/** True for a public https URL the form can pass on. The server decides (it refuses private addresses at once). */
export function urlLooksOk(u: string): boolean {
  try {
    const p = new URL(u);
    return (
      p.protocol === 'https:' && p.hostname !== '' && p.username === '' && p.password === '' && p.hash === ''
    );
  } catch {
    return false;
  }
}

export const URL_PROBLEM =
  'This URL was refused. It must start with https:// and name a public host. Private addresses, localhost, single-label names and names that end in .internal, .local, .lan or .home.arpa are not allowed.';

/** What each delivery state means, in plain words (the log legend). */
export const DELIVERY_STATES: { state: string; text: string }[] = [
  {
    state: 'pending',
    text: 'Waiting for the next try. Tries come after 1 minute, 5 minutes, 30 minutes, 2 hours and 12 hours.',
  },
  { state: 'sending', text: 'Being sent now.' },
  { state: 'sent', text: 'The receiver answered with a 2xx status.' },
  { state: 'skipped', text: 'Not sent on purpose. The reason is in brackets.' },
  { state: 'dead', text: 'All tries failed, or the receiver refused it. There are no more tries.' },
];

/** "Issues, Comments and Cycles" for the ticked resources, in the order the page lists them. */
export function resourceNames(resources: readonly string[]): string {
  const names = WEBHOOK_RESOURCES.filter((r) => resources.includes(r.value)).map((r) => r.label);
  if (names.length <= 1) return names.join('');
  return `${names.slice(0, -1).join(', ')} and ${names[names.length - 1]}`;
}

type Action = 'create' | 'save' | 'remove' | 'test' | 'rotate' | 'log' | 'redeliver';

/** A fixed sentence for a failed action. */
export function webhookErrorText(
  err: unknown,
  action: Action,
  limit: number = WEBHOOK_LIMIT_FALLBACK,
): string {
  if (!(err instanceof ApiError)) return 'Something went wrong. Try again.';
  if (err.status === 0) return 'Could not reach the server. Check your connection and try again.';
  if (err.status === 401) return 'You are signed out. Sign in again.';
  if (err.status === 403) return 'You need admin access to change the webhooks.';
  if (err.status === 404) return 'This webhook no longer exists.';
  if (err.status === 429) return 'You sent many test deliveries. Wait a moment and try again.';
  if (action === 'redeliver') {
    if (err.status === 409)
      return 'This delivery cannot be sent again now. It must be dead or skipped, and the webhook must be on.';
    return 'Could not send the delivery again. Try again.';
  }
  if (action === 'test') {
    if (err.code === 'chat_send_failed') {
      const word = /chat_[a-z_]+/.exec(err.message)?.[0] ?? '';
      return `The test delivery was not sent. ${WEBHOOK_WORDS[word] ?? 'The receiver did not accept it.'}`;
    }
    if (err.status === 409) return WEBHOOK_WORDS.chat_unreadable!;
    return 'The test delivery failed. Try again.';
  }
  if (action === 'create' || action === 'save') {
    if (err.code === 'encryption_unavailable')
      return 'This server has no SETTINGS_ENCRYPTION_KEY, so it cannot store the webhook.';
    if (err.code === 'integration_limit') return `An org may have at most ${limit} webhooks.`;
    if (err.status === 409) return 'A webhook with this name exists. Choose another name.';
    if (err.status === 400 && /^teamId/.test(err.message))
      return 'Choose a team of this org that is not archived.';
    if (err.status === 400 && /^eventTypes/.test(err.message))
      return 'Choose only events of the resources you ticked.';
    if (err.status === 400) return URL_PROBLEM;
    return action === 'create'
      ? 'Could not add the webhook. Try again.'
      : 'Could not save the webhook. Try again.';
  }
  if (action === 'rotate') {
    if (err.status === 409) return WEBHOOK_WORDS.chat_unreadable!;
    return 'Could not make a new secret. Try again.';
  }
  if (action === 'log') return 'Could not load the delivery log. Try again.';
  return 'Could not remove the webhook. Try again.';
}
