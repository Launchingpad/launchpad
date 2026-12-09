import { useState, type FormEvent } from 'react';
import { ApiError } from '../../api/errors';
import type { SavedView, SavedViewScope } from '../../api/types';
import { Dialog } from '../../ui/Dialog';
import ui from '../../styles/ui.module.css';
import styles from './views.module.css';

export interface ViewValues {
  name: string;
  description: string;
  scope: SavedViewScope;
}

function errorText(err: unknown): string {
  if (err instanceof ApiError) {
    if (err.status === 0) return 'Could not reach the server. Check your connection and try again.';
    if (err.status === 403) return 'You cannot change this view.';
    if (err.status === 404) return 'This view is gone. Reload the page.';
    if (err.status === 400) return err.message;
    if (err.status === 429) return 'Too many requests. Wait a moment and try again.';
  }
  return 'Could not save the view. Try again.';
}

/**
 * Create, edit or rename a view (LAUN-253). `rename` asks for the name only. The scope is the owner's choice,
 * so `canScope` is false for an org admin who is not the owner (the server answers 403 to it).
 */
export function SaveViewDialog({
  mode,
  initial,
  canScope = true,
  onSubmit,
  onClose,
}: {
  mode: 'create' | 'edit' | 'rename';
  initial?: Partial<ViewValues>;
  canScope?: boolean;
  onSubmit: (v: ViewValues) => Promise<SavedView>;
  onClose: (saved?: SavedView) => void;
}) {
  const [name, setName] = useState(initial?.name ?? '');
  const [description, setDescription] = useState(initial?.description ?? '');
  const [scope, setScope] = useState<SavedViewScope>(initial?.scope ?? 'personal');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const title = mode === 'create' ? 'Create view' : mode === 'rename' ? 'Rename view' : 'Edit view';

  const submit = async (e: FormEvent) => {
    e.preventDefault();
    if (!name.trim()) {
      setError('Give the view a name.');
      return;
    }
    setBusy(true);
    setError(null);
    try {
      onClose(await onSubmit({ name: name.trim(), description: description.trim(), scope }));
    } catch (err) {
      setError(errorText(err));
      setBusy(false);
    }
  };

  return (
    <Dialog title={title} width={480} onClose={() => onClose()}>
      <form onSubmit={(e) => void submit(e)} className={styles.form}>
        <div className={ui.field}>
          <label htmlFor="view-name">Name</label>
          <input
            id="view-name"
            className={ui.input}
            value={name}
            maxLength={100}
            data-autofocus
            onChange={(e) => setName(e.target.value)}
          />
        </div>
        {mode !== 'rename' && (
          <>
            <div className={ui.field}>
              <label htmlFor="view-description">Description (optional)</label>
              <textarea
                id="view-description"
                className={ui.textarea}
                rows={3}
                maxLength={2000}
                value={description}
                onChange={(e) => setDescription(e.target.value)}
              />
            </div>
            <div className={ui.field}>
              <label htmlFor="view-scope">Save to</label>
              <select
                id="view-scope"
                className={ui.select}
                value={scope}
                disabled={!canScope}
                onChange={(e) => setScope(e.target.value as SavedViewScope)}
              >
                <option value="personal">Personal</option>
                <option value="workspace">Workspace</option>
              </select>
              {scope === 'workspace' && (
                <p className={styles.hint}>
                  Every member sees this view. It keeps the filters only; each person sees the issues they may
                  see.
                </p>
              )}
            </div>
          </>
        )}
        {error && (
          <p role="alert" className={`${ui.banner} ${ui.errorBanner}`}>
            {error}
          </p>
        )}
        <div className={styles.footer}>
          <button type="button" className={`${ui.btn} ${ui.ghost}`} onClick={() => onClose()}>
            Cancel
          </button>
          <button type="submit" className={`${ui.btn} ${ui.primary}`} disabled={busy}>
            {busy ? 'Saving…' : mode === 'create' ? 'Create view' : 'Save'}
          </button>
        </div>
      </form>
    </Dialog>
  );
}
