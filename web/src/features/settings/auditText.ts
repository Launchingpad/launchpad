import { ApiError } from '../../api/errors';
import type { AuditItem } from '../../api/types';

/** The fixed words of the audit log (decisions-T89 #1) and the sentence for each. No server text reaches the screen. */
export const auditActions: Record<string, string> = {
  'login.succeeded': 'Signed in',
  'session.revoked': 'Revoked a session',
  'session.revoked_others': 'Signed out other sessions',
  'token.created': 'Created a token',
  'token.revoked': 'Revoked a token',
  'agent.created': 'Created an agent',
  'agent.deleted': 'Deleted an agent',
  'agent.updated': 'Changed an agent',
  'invite.created': 'Created an invite',
  'invite.revoked': 'Revoked an invite',
  'invite.accepted': 'Accepted an invite',
  'signup.approved': 'Approved a sign-up',
  'signup.rejected': 'Rejected a sign-up',
  'member.removed': 'Removed a member',
  'member.role_changed': 'Changed a member’s role',
  'member.left': 'Left the organisation',
  'user.email_changed': 'Changed the login email',
  'signup.purged': 'Cleared the unconfirmed sign-up requests',
  'member.access_changed': 'Changed a member’s team access',
  'audit.retention_changed': 'Changed the audit log retention',
  'org.updated': 'Changed the organisation settings',
  'team.created': 'Created a team',
  'team.updated': 'Changed a team',
  'team.deleted': 'Deleted a team',
  'chat_service.updated': 'Changed a chat service',
  'push.updated': 'Changed mobile push',
  'agent_guidance.updated': 'Changed the agent guidance',
  'git_identity.removed': 'Removed a git handle link',
};

/** A historic `member.removed` row with detail `self` is a leave (T88 wrote it before `member.left`). */
export function isLegacyLeave(action: string, detail?: string | null): boolean {
  return action === 'member.removed' && detail === 'self';
}

export function actionLabel(action: string, detail?: string | null): string {
  if (isLegacyLeave(action, detail)) return 'Left the organisation';
  return auditActions[action] ?? action;
}

/** The install-level actions (decisions-T89 #1, #10) and the backup changes, which the platform log shows. */
export const platformAuditActions: Record<string, string> = {
  'platform_admin.added': 'Added a platform admin',
  'platform_admin.removed': 'Removed a platform admin',
  'platform_settings.updated': 'Changed the platform settings',
  'move.export_started': 'Started a move export',
  'move.restored': 'Restored a move file',
};

/** The action filter value for every backup change: the server takes `backup.` alone as "any backup kind". */
export const BACKUP_FILTER = 'backup.';

/** A backup change is `backup.<kind>`; the kind is a fixed word. */
export function platformActionLabel(action: string): string {
  if (platformAuditActions[action]) return platformAuditActions[action];
  if (action.startsWith('backup.')) return `Backups: ${action.slice(7).replace(/_/g, ' ')}`;
  return action;
}

const details: Record<string, string> = {
  few: 'a few',
  many: 'many',
  self: 'this session',
  other: 'another session',
  web: 'on the web',
  native: 'in an app',
  account_deleted: 'the account was deleted',
  changed: '',
};

const bucketRe = /^(lowered|raised|kept)_d(\d+)_to_d(\d+)$/;

/** The fixed detail word as a phrase; an unknown word shows as it is (it is a fixed word, never a value). */
export function detailLabel(detail: string | null): string {
  if (!detail) return '';
  const m = bucketRe.exec(detail);
  if (m) {
    const [, verb, from, to] = m;
    if (verb === 'kept') return `kept at up to ${from} days`;
    return `${verb} from up to ${from} days to up to ${to} days`;
  }
  return details[detail] ?? detail;
}

/** Who did it. A feed row whose actor is gone (a removed member) says so; a row with no actor is the system. */
export function whoLabel(it: Pick<AuditItem, 'actorName' | 'actorId' | 'via'>): string {
  if (it.actorName) return it.actorName;
  if (it.actorId) return 'A deleted account';
  if (it.via === 'cli') return 'An operator on the server';
  return it.via === 'feed' ? 'A removed member' : 'The system';
}

/**
 * What the row is about, from the fixed type word. A person or a team is named from the lists the page already
 * holds (members, teams); one that is gone shows a fixed sentence. The server sends ids only.
 */
export function subjectLabel(
  it: Pick<AuditItem, 'subjectType' | 'subjectId'> & { actorId?: string | null },
  people: ReadonlyMap<string, string>,
  teams: ReadonlyMap<string, string>,
): string {
  const id = it.subjectId ?? '';
  switch (it.subjectType) {
    case 'user':
    case 'member':
      // A person who left is no longer in the members list: the row they made about themselves says so.
      return people.get(id) ?? (id && it.actorId === id ? 'Themselves' : 'A deleted or unknown person');
    case 'team':
      return teams.get(id) ?? 'A deleted or unknown team';
    case 'org':
      return 'The organisation';
    case 'token':
      return 'A token';
    case 'session':
      return 'A session';
    case 'invite':
      return 'An invite';
    case 'signup':
      return 'A sign-up request';
    default:
      return '';
  }
}

/** What a platform row is about. The page holds no member list of other orgs, so a person is not named. */
export function platformSubjectLabel(it: Pick<AuditItem, 'subjectType'>): string {
  switch (it.subjectType) {
    case 'user':
      return 'A person';
    case 'backup_destination':
      return 'A backup destination';
    default:
      return '';
  }
}

/** "will change to 30 days on 26 Nov 2026" for a lowered retention that waits. */
export function pendingText(days: number, at: string): string {
  return `Will change to ${days} days on ${new Date(at).toLocaleDateString(undefined, { day: 'numeric', month: 'short', year: 'numeric' })}. Until then the current value stays in force.`;
}

export const RETENTION_MIN = 30;
export const RETENTION_MAX = 3650;

export function auditLoadText(err: unknown): string {
  if (!(err instanceof ApiError)) return 'Something went wrong. Try again.';
  if (err.status === 0) return 'Could not reach the server. Check your connection and try again.';
  if (err.status === 401) return 'You are signed out. Sign in again.';
  if (err.status === 403) return 'Only an org admin on a person account can read the audit log.';
  return 'The server had a problem. Try again.';
}

export function auditSaveText(err: unknown): string {
  if (err instanceof ApiError && err.status === 400)
    return `Use a whole number of days from ${RETENTION_MIN} to ${RETENTION_MAX}.`;
  return auditLoadText(err);
}

export function auditCsvText(err: unknown): string {
  return `Could not download the file. ${auditLoadText(err)}`;
}
