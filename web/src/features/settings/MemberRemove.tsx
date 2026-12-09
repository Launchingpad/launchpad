import { useState } from 'react';
import { ApiError } from '../../api/errors';
import { useRemoveMember } from '../../api/queries';
import type { Member } from '../../api/types';
import { Dialog } from '../../ui/Dialog';
import ui from '../../styles/ui.module.css';
import styles from './settings.module.css';
import { touchClass } from './OrganisationPage';

export function removeMemberErrorText(err: unknown): string {
  if (err instanceof ApiError) {
    switch (err.status) {
      case 0:
        return 'Could not reach the server. Check your connection and try again.';
      case 403:
        return 'You need admin access to remove a member.';
      case 404:
        return 'The server cannot find this member. They may be removed already. Reload the page.';
      case 409:
        return err.message;
      case 429:
        return 'Too many requests. Wait a moment and try again.';
    }
  }
  return 'Could not remove the member. Try again.';
}

/** Remove one member from the org (decisions-T54). Their tokens end; their work stays with no author or assignee. */
export function RemoveMemberDialog({ member, onClose }: { member: Member; onClose: () => void }) {
  const remove = useRemoveMember();
  const [error, setError] = useState<string | null>(null);
  return (
    <Dialog className={touchClass} title={`Remove ${member.name}?`} width={460} onClose={onClose}>
      <p>
        This removes <code>{member.username}</code> from the org. Their tokens stop working at once, and their
        team access, follows and inbox are deleted. If this is their only org, their account is deleted too.
        The issues they created or were assigned, and their comments and documents, stay, with no author or
        assignee. This cannot be undone.
      </p>
      {error && (
        <p role="alert" className={`${ui.banner} ${ui.errorBanner}`}>
          {error}
        </p>
      )}
      <div className={styles.actions}>
        <button type="button" className={`${ui.btn} ${ui.ghost}`} onClick={onClose} data-autofocus>
          Cancel
        </button>
        <button
          type="button"
          className={`${ui.btn} ${ui.danger}`}
          disabled={remove.isPending}
          onClick={() =>
            remove.mutate(member.id, {
              onSuccess: onClose,
              onError: (e) => setError(removeMemberErrorText(e)),
            })
          }
        >
          {remove.isPending ? 'Removing…' : 'Remove member'}
        </button>
      </div>
    </Dialog>
  );
}
