import { useState } from 'react';
import { ApiError } from '../../api/errors';
import { useMembers } from '../../api/queries';
import { useProjectMemberWrites, useProjectMembers } from '../../api/projectMembers';
import type { Project } from '../../api/types';
import { useAuthedSession } from '../auth/session';
import { useIsOrgAdmin } from '../settings/access';
import { SkeletonRows } from '../../ui/States';
import ui from '../../styles/ui.module.css';
import styles from './projects.module.css';

/**
 * The Members section of the project page (LAUN-357, decisions-T114). A member is a person named on the project; it
 * grants no access. Anyone can join or leave themself; an org admin or the project lead adds and removes others.
 * A new member follows the project with the default choices (the follow button shows it). Agents cannot be members.
 */
export function ProjectMembers({ project, canEdit }: { project: Project; canEdit: boolean }) {
  const me = useAuthedSession().user.id;
  const isAdmin = useIsOrgAdmin();
  const manage = canEdit && (isAdmin || project.lead?.id === me);
  const q = useProjectMembers(project.id);
  const people = useMembers();
  const { add, remove } = useProjectMemberWrites(project.id);
  const [pick, setPick] = useState('');
  const failed = add.error ?? remove.error;
  // A new attempt clears the error of the other one, so a stale message never stays.
  const startAdd = (user: string, onSuccess?: () => void) => {
    remove.reset();
    add.mutate(user, { onSuccess });
  };
  const startRemove = (user: string) => {
    add.reset();
    remove.mutate(user);
  };
  const members = q.data ?? [];
  const isMember = members.some((m) => m.id === me);
  const candidates = (people.data ?? []).filter((u) => !u.isAgent && !members.some((m) => m.id === u.id));

  return (
    <section aria-labelledby="members-h" className={styles.updates}>
      <h2 id="members-h" className={styles.h2}>
        Members
      </h2>
      {q.isPending ? (
        <SkeletonRows />
      ) : q.isError ? (
        <p className={styles.muted}>
          Could not load members.{' '}
          <button type="button" className={`${ui.btn} ${ui.ghost}`} onClick={() => void q.refetch()}>
            Try again
          </button>
        </p>
      ) : (
        <>
          {members.length === 0 ? (
            <p className={styles.muted}>No members yet.</p>
          ) : (
            <ul className={styles.msList}>
              {members.map((m) => (
                <li key={m.id} className={styles.ms}>
                  <span className={styles.msName}>
                    {m.name}
                    {m.id === project.lead?.id && <span className={styles.muted}> (lead)</span>}
                  </span>
                  {(manage || m.id === me) && canEdit && (
                    <button
                      type="button"
                      className={`${ui.btn} ${ui.ghost}`}
                      disabled={remove.isPending}
                      aria-label={m.id === me ? 'Leave project' : `Remove ${m.name}`}
                      onClick={() => startRemove(m.id)}
                    >
                      {m.id === me ? 'Leave' : 'Remove'}
                    </button>
                  )}
                </li>
              ))}
            </ul>
          )}
          {canEdit && !isMember && (
            <button
              type="button"
              className={`${ui.btn} ${ui.ghost}`}
              disabled={add.isPending}
              onClick={() => startAdd('me')}
            >
              Join project
            </button>
          )}
          {manage && candidates.length > 0 && (
            <form
              className={styles.memberAdd}
              aria-label="Add a member"
              onSubmit={(e) => {
                e.preventDefault();
                if (!pick) return;
                startAdd(pick, () => setPick(''));
              }}
            >
              <label htmlFor="pm-add" className={styles.srOnly}>
                Add a member
              </label>
              <select
                id="pm-add"
                className={ui.select}
                value={pick}
                onChange={(e) => setPick(e.target.value)}
              >
                <option value="">Add a member...</option>
                {candidates.map((u) => (
                  <option key={u.id} value={u.username}>
                    {u.name}
                  </option>
                ))}
              </select>
              <button type="submit" className={`${ui.btn} ${ui.primary}`} disabled={!pick || add.isPending}>
                Add
              </button>
            </form>
          )}
          {failed && (
            <div role="alert">
              {failed instanceof ApiError && failed.status === 403
                ? 'Only an org admin or the project lead can change another person.'
                : 'Could not change the members.'}
            </div>
          )}
        </>
      )}
    </section>
  );
}
