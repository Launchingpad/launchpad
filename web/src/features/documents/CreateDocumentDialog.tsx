import { useRef, useState } from 'react';
import { useNavigate } from 'react-router-dom';
import { useCreateDocument, type DocumentParent } from '../../api/documents';
import { useDocumentTemplates } from '../../api/documentTemplates';
import { errorMessage } from '../../api/errors';
import { useOrgSlug } from '../../api/org';
import { uuid } from '../../lib/uuid';
import { Dialog } from '../../ui/Dialog';
import ui from '../../styles/ui.module.css';
import styles from './documentsPage.module.css';

/** The New document dialog (LAUN-381): a title and optional markdown, attached to the parent the list is about. */
export function CreateDocumentDialog({
  parent,
  parentLabel,
  onClose,
}: {
  parent: DocumentParent;
  /** Says where the document will live, e.g. "the project Apollo". Absent for an org-level document. */
  parentLabel?: string;
  onClose: () => void;
}) {
  const org = useOrgSlug();
  const nav = useNavigate();
  const create = useCreateDocument();
  const [title, setTitle] = useState('');
  const [content, setContent] = useState('');
  const [error, setError] = useState<string | null>(null);
  // LAUN-383 (decisions-T144 #8): the templates the caller can read. A team page lists that team's and the org's.
  const templates = useDocumentTemplates(true, parent.kind === 'team' ? parent.id : undefined);
  const [templateId, setTemplateId] = useState('');
  // What the chosen template put in the form. A field is free while it is empty or still holds that text, so a
  // typed title or text is never overwritten by another template or by "No template".
  const applied = useRef<{ title: string; content: string }>({ title: '', content: '' });
  const pick = (id: string) => {
    setTemplateId(id);
    const t = templates.data?.find((x) => x.id === id);
    const next = { title: t?.title ?? '', content: t?.content ?? '' };
    // The updaters run later, so they must read the old text from a copy, not from the ref this function changes.
    const prev = applied.current;
    setTitle((cur) => (cur === '' || cur === prev.title ? next.title : cur));
    setContent((cur) => (cur === '' || cur === prev.content ? next.content : cur));
    applied.current = next;
  };
  const sent = useRef(false);
  // A retry of the same draft keeps its key; a changed draft takes a new one.
  const attempt = useRef<{ key: string; draft: string } | null>(null);

  const submit = (e: React.FormEvent) => {
    e.preventDefault();
    const t = title.trim();
    if (!t || sent.current) return;
    const draft = JSON.stringify([t, content]);
    if (!attempt.current || attempt.current.draft !== draft) attempt.current = { key: uuid(), draft };
    sent.current = true;
    setError(null);
    create.mutate(
      { title: t, content, parent, key: attempt.current.key },
      {
        onSuccess: (d) => {
          onClose();
          nav(`/${org}/documents/${d.id}`);
        },
        onError: (err) => {
          sent.current = false;
          setError(errorMessage(err));
        },
      },
    );
  };

  return (
    <Dialog title="New document" width={560} onClose={onClose}>
      <form onSubmit={submit} className={styles.form}>
        {parentLabel && <p className={ui.hint}>It will be attached to {parentLabel}.</p>}
        {(templates.data?.length ?? 0) > 0 && (
          <div className={ui.field}>
            <label htmlFor="doc-template">Template</label>
            <select
              id="doc-template"
              className={ui.select}
              value={templateId}
              onChange={(e) => pick(e.target.value)}
            >
              <option value="">No template</option>
              {(templates.data ?? []).map((t) => (
                <option key={t.id} value={t.id}>
                  {t.teamKey ? `${t.name} (${t.teamKey})` : t.name}
                </option>
              ))}
            </select>
          </div>
        )}
        <div className={ui.field}>
          <label htmlFor="doc-title">Title</label>
          <input
            id="doc-title"
            className={ui.input}
            value={title}
            maxLength={255}
            required
            data-autofocus
            onChange={(e) => setTitle(e.target.value)}
          />
        </div>
        <div className={ui.field}>
          <label htmlFor="doc-content">Content (markdown, optional)</label>
          <textarea
            id="doc-content"
            className={ui.textarea}
            rows={8}
            maxLength={200000}
            value={content}
            onChange={(e) => setContent(e.target.value)}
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
          <button
            type="submit"
            className={`${ui.btn} ${ui.primary}`}
            disabled={create.isPending || !title.trim()}
          >
            {create.isPending ? 'Creating…' : 'Create document'}
          </button>
        </div>
      </form>
    </Dialog>
  );
}
