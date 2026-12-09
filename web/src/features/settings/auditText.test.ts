import { describe, expect, it } from 'vitest';
import {
  actionLabel,
  detailLabel,
  platformActionLabel,
  platformSubjectLabel,
  subjectLabel,
  whoLabel,
} from './auditText';

describe('audit text (LAUN-321)', () => {
  it('says who for each shape of actor', () => {
    expect(whoLabel({ actorName: 'Chen', actorId: 'u1', via: 'pat' })).toBe('Chen');
    expect(whoLabel({ actorName: null, actorId: 'u1', via: 'pat' })).toBe('A deleted account');
    expect(whoLabel({ actorName: null, actorId: null, via: 'feed' })).toBe('A removed member');
    expect(whoLabel({ actorName: null, actorId: null, via: 'system' })).toBe('The system');
  });

  it('names a subject only from the lists it is given', () => {
    const people = new Map([['u1', 'Chen']]);
    const teams = new Map([['t1', 'Orbit (ORB)']]);
    expect(subjectLabel({ subjectType: 'member', subjectId: 'u1' }, people, teams)).toBe('Chen');
    expect(subjectLabel({ subjectType: 'user', subjectId: 'x' }, people, teams)).toBe(
      'A deleted or unknown person',
    );
    expect(subjectLabel({ subjectType: 'team', subjectId: 't1' }, people, teams)).toBe('Orbit (ORB)');
    expect(subjectLabel({ subjectType: 'token', subjectId: 'x' }, people, teams)).toBe('A token');
    expect(subjectLabel({ subjectType: null, subjectId: null }, people, teams)).toBe('');
  });

  it('shows Themselves when a person who left made the row about themselves', () => {
    const none = new Map<string, string>();
    expect(subjectLabel({ subjectType: 'user', subjectId: 'u9', actorId: 'u9' }, none, none)).toBe(
      'Themselves',
    );
    expect(subjectLabel({ subjectType: 'user', subjectId: 'u9', actorId: 'u1' }, none, none)).toBe(
      'A deleted or unknown person',
    );
  });

  it('labels the leave and email rows, and a historic member.removed/self as a leave', () => {
    expect(actionLabel('member.left')).toBe('Left the organisation');
    expect(actionLabel('user.email_changed')).toBe('Changed the login email');
    expect(actionLabel('member.removed', 'self')).toBe('Left the organisation');
    expect(actionLabel('member.removed', null)).toBe('Removed a member');
  });

  it('turns a bucket word into a phrase and leaves other words alone', () => {
    expect(detailLabel('raised_d30_to_d90')).toBe('raised from up to 30 days to up to 90 days');
    expect(detailLabel('kept_d90_to_d90')).toBe('kept at up to 90 days');
    expect(detailLabel('self')).toBe('this session');
    expect(detailLabel(null)).toBe('');
  });

  it('LAUN-373: names an operator, a size word, a purge and the install-level rows', () => {
    expect(whoLabel({ actorName: null, actorId: null, via: 'cli' })).toBe('An operator on the server');
    expect(detailLabel('few')).toBe('a few');
    expect(detailLabel('many')).toBe('many');
    expect(platformActionLabel('platform_admin.added')).toBe('Added a platform admin');
    expect(platformActionLabel('backup.destination_added')).toBe('Backups: destination added');
    expect(platformSubjectLabel({ subjectType: 'backup_destination' })).toBe('A backup destination');
    expect(platformSubjectLabel({ subjectType: 'user' })).toBe('A person');
  });
});
