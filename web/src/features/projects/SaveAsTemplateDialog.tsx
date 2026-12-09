import { useState, type FormEvent } from 'react';
import { Link } from 'react-router-dom';
import { useOrgSlug } from '../../api/org';
import { ApiError } from '../../api/errors';
import { useSaveProjectAsTemplate } from '../../api/projectTemplates';
import type { Project } from '../../api/types';
import { Dialog } from '../../ui/Dialog';
import ui from '../../styles/ui.module.css';
import styles from './projects.module.css';

function errorText(err: unknown): string {
  if (err instanceof ApiError) {
    if (err.status === 0) return 'Could not reach the server. Check your connection and try again.';
    if (err.status === 403) return 'You need admin access to make a template.';
    if (err.status === 404) return 'This project is gone. Reload the page.';
    if (err.status === 409) return 'A template with this name already exists. Use another name.';
    if (err.status === 400) return err.message || 'The template is not valid. Check the name.';
    if (err.status === 429) return 'Too many requests. Wait a moment and try again.';
  }
  return 'Could not make the template. Try again.';
}

/** LAUN-380 (decisions-T142): copy a project into a new org template. The server copies only what you see. */
export function SaveAsTemplateDialog({ project, onClose }: { project: Project; onClose: () => void }) {
  const org = useOrgSlug();
  const save = useSaveProjectAsTemplate();
  const [name, setName] = useState(`${project.name} template`.slice(0, 100));
  const [error, setError] = useState<string | null>(null);
  const [done, setDone] = useState(false);

  function submit(e: FormEvent) {
    e.preventDefault();
    setError(null);
    if (!name.trim()) {
      setError('Enter a name for the template.');
      return;
    }
    save.mutate(
      { projectId: project.id, name: name.trim() },
      { onSuccess: () => setDone(true), onError: (err) => setError(errorText(err)) },
    );
  }

  return (
    <Dialog title="Save as template" width={460} onClose={onClose}>
      {done ? (
        <>
          <p role="status">
            Template saved. <Link to={`/${org}/settings/project-templates`}>Open project templates</Link> to
            edit it.
          </p>
          <div className={styles.footer}>
            <button type="button" className={`${ui.btn} ${ui.primary}`} onClick={onClose} data-autofocus>
              Close
            </button>
          </div>
        </>
      ) : (
        <form onSubmit={submit}>
          <p>
            This copies the description, status, lead, labels, open milestones and open issues of{' '}
            {project.name} into an org template. Dates become days from the project start. Closed issues and
            issue states are not copied.
          </p>
          <div className={ui.field}>
            <label htmlFor="sat-name">Template name</label>
            <input
              id="sat-name"
              className={ui.input}
              value={name}
              maxLength={100}
              autoComplete="off"
              onChange={(e) => setName(e.target.value)}
              data-autofocus
            />
          </div>
          {error && (
            <p role="alert" className={`${ui.banner} ${ui.errorBanner}`}>
              {error}
            </p>
          )}
          <div className={styles.footer}>
            <button type="button" className={`${ui.btn} ${ui.ghost}`} onClick={onClose}>
              Cancel
            </button>
            <button type="submit" className={`${ui.btn} ${ui.primary}`} disabled={save.isPending}>
              {save.isPending ? 'Saving…' : 'Save template'}
            </button>
          </div>
        </form>
      )}
    </Dialog>
  );
}
