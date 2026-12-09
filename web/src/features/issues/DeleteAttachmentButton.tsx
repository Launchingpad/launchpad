import { useState } from 'react';
import { ApiError } from '../../api/errors';
import { useDeleteAttachment } from '../../api/queries';
import type { Attachment } from '../../api/types';
import { Dialog } from '../../ui/Dialog';
import ui from '../../styles/ui.module.css';
import { useAuthedSession } from '../auth/session';
import { useIsOrgAdmin } from '../settings/access';
import detail from './detail.module.css';

function deleteAttachmentError(err: unknown): string {
  if (err instanceof ApiError) {
    if (err.status === 0) return 'Could not reach the server. Check your connection and try again.';
    if (err.status === 403) return 'Only the person who added this file, or an admin, can delete it.';
    if (err.status === 404) return 'This file is already gone. Reload the page.';
  }
  return 'Could not delete the file. Try again.';
}

/**
 * Delete control of one attachment (LAUN-331, decisions-T49): shown to who added it and to org admins; it asks first.
 * The file leaves the store with the row. A link to it in the description is not changed.
 */
export function DeleteAttachmentButton({ a }: { a: Attachment }) {
  const { user } = useAuthedSession();
  const isAdmin = useIsOrgAdmin();
  const del = useDeleteAttachment();
  const [open, setOpen] = useState(false);
  const [error, setError] = useState<string | null>(null);
  if (!isAdmin && a.creator?.id !== user.id) return null;
  const name = a.filename || a.title || 'attachment';
  return (
    <>
      <button
        type="button"
        className={`${ui.btn} ${ui.ghost} ${detail.attDelete}`}
        aria-label={`Delete ${name}`}
        onClick={() => {
          setError(null);
          setOpen(true);
        }}
      >
        Delete
      </button>
      {open && (
        <Dialog title="Delete this file?" width={440} onClose={() => setOpen(false)}>
          <p>
            This deletes {name} for good. You cannot undo it. A link to it in the description stays and stops
            working.
          </p>
          {error && (
            <p role="alert" className={`${ui.banner} ${ui.errorBanner}`}>
              {error}
            </p>
          )}
          <div className={detail.dialogFooter}>
            <button
              type="button"
              className={`${ui.btn} ${ui.ghost}`}
              onClick={() => setOpen(false)}
              data-autofocus
            >
              Cancel
            </button>
            <button
              type="button"
              className={`${ui.btn} ${ui.dangerSolid}`}
              disabled={del.isPending}
              onClick={() =>
                del.mutate(a.id, {
                  onSuccess: () => setOpen(false),
                  onError: (e) => {
                    // 404: it is gone already, which is what was asked for.
                    if (e instanceof ApiError && e.status === 404) return setOpen(false);
                    setError(deleteAttachmentError(e));
                  },
                })
              }
            >
              {del.isPending ? 'Deleting…' : 'Delete file'}
            </button>
          </div>
        </Dialog>
      )}
    </>
  );
}
