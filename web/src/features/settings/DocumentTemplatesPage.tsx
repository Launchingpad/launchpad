import { useMemo, useState, type FormEvent } from 'react';
import {
  useCreateDocumentTemplate,
  useDeleteDocumentTemplate,
  useDocumentTemplates,
  useUpdateDocumentTemplate,
} from '../../api/documentTemplates';
import { useTeams } from '../../api/queries';
import type { DocumentTemplate } from '../../api/types';
import ui from '../../styles/ui.module.css';
import { Dialog } from '../../ui/Dialog';
import { EmptyState, SkeletonRows } from '../../ui/States';
import { FixedError } from './FixedError';
import {
  CONTENT_RULE,
  NAME_RULE,
  TITLE_RULE,
  actionText,
  saveError,
  type DocumentTemplateField,
} from './documentTemplateText';
import styles from './products.module.css';
import settings from './settings.module.css';
import { SettingsCard, SettingsPage } from './SettingsParts';

type Open = { kind: 'create' } | { kind: 'edit' | 'delete'; id: string } | null;

/** Settings, Document templates (LAUN-383, decisions-T144). Admin only: SettingsLayout keeps everyone else out. */
export function DocumentTemplatesPage() {
  const templates = useDocumentTemplates();
  const [open, setOpen] = useState<Open>(null);
  const current = open && open.kind !== 'create' ? templates.data?.find((t) => t.id === open.id) : undefined;
  const close = () => setOpen(null);
  // The org templates first (the server sorts so), then each team's.
  const groups = useMemo(() => {
    const out: { key: string; title: string; items: DocumentTemplate[] }[] = [];
    for (const t of templates.data ?? []) {
      const key = t.teamKey ?? '';
      let g = out.find((x) => x.key === key);
      if (!g) out.push((g = { key, title: key ? `Team ${key}` : 'Whole org', items: [] }));
      g.items.push(t);
    }
    return out;
  }, [templates.data]);

  return (
    <SettingsPage
      title="Document templates"
      description="A template gives a new document a title and a starting text. A template for the whole org is offered everywhere. A team template is offered to the members who see that team. Pick one in the New document dialog."
    >
      <div className={styles.touch}>
        <div className={styles.toolbar}>
          <button
            type="button"
            className={`${ui.btn} ${ui.primary}`}
            onClick={() => setOpen({ kind: 'create' })}
          >
            Create a template
          </button>
        </div>
        {templates.isPending ? (
          <SkeletonRows n={3} />
        ) : templates.isError ? (
          <FixedError
            error={templates.error}
            onRetry={() => void templates.refetch()}
            title="Could not load document templates"
          />
        ) : groups.length === 0 ? (
          <EmptyState title="No document templates yet">
            <p>Create the first template, then pick it in the New document dialog.</p>
          </EmptyState>
        ) : (
          groups.map((g) => (
            <SettingsCard key={g.key || 'org'}>
              <h2 className={settings.fieldHint} id={`dtpl-group-${g.key || 'org'}`}>
                {g.title}
              </h2>
              <ul className={styles.list} aria-labelledby={`dtpl-group-${g.key || 'org'}`}>
                {g.items.map((t) => (
                  <li key={t.id} className={styles.item}>
                    <div className={styles.text}>
                      <span className={styles.name}>{t.name}</span>
                      {t.content && <span className={styles.meta}>{t.content.slice(0, 120)}</span>}
                    </div>
                    <div className={styles.rowActions}>
                      <button
                        type="button"
                        className={`${ui.btn} ${ui.ghost}`}
                        aria-label={`Edit ${t.name}`}
                        onClick={() => setOpen({ kind: 'edit', id: t.id })}
                      >
                        Edit
                      </button>
                      <button
                        type="button"
                        className={`${ui.btn} ${ui.danger}`}
                        aria-label={`Delete ${t.name}`}
                        onClick={() => setOpen({ kind: 'delete', id: t.id })}
                      >
                        Delete
                      </button>
                    </div>
                  </li>
                ))}
              </ul>
            </SettingsCard>
          ))
        )}
      </div>
      {open?.kind === 'create' && <TemplateFormDialog onClose={close} />}
      {open?.kind === 'edit' && current && (
        <TemplateFormDialog key={current.id} template={current} onClose={close} />
      )}
      {open?.kind === 'delete' && current && <DeleteTemplateDialog template={current} onClose={close} />}
    </SettingsPage>
  );
}

type Errors = Partial<Record<DocumentTemplateField, string>>;

/** Create (`template` absent) or edit. The scope is chosen on create and never changes. */
function TemplateFormDialog({ template, onClose }: { template?: DocumentTemplate; onClose: () => void }) {
  const create = useCreateDocumentTemplate();
  const update = useUpdateDocumentTemplate();
  const teams = useTeams();
  const [team, setTeam] = useState(template?.teamKey ?? '');
  const [name, setName] = useState(template?.name ?? '');
  const [title, setTitle] = useState(template?.title ?? '');
  const [content, setContent] = useState(template?.content ?? '');
  const [errors, setErrors] = useState<Errors>({});
  const [banner, setBanner] = useState<string | null>(null);
  const pending = create.isPending || update.isPending;

  async function submit(e: FormEvent) {
    e.preventDefault();
    setBanner(null);
    const n = name.trim();
    const found: Errors = {};
    if (n.length < 1 || [...n].length > 100) found.name = NAME_RULE;
    if ([...title].length > 255) found.title = TITLE_RULE;
    if ([...content].length > 20000) found.content = CONTENT_RULE;
    setErrors(found);
    const first = (['name', 'title', 'content'] as const).find((f) => found[f]);
    if (first) {
      document.getElementById(`dtpl-${first}`)?.focus();
      return;
    }
    try {
      if (!template) await create.mutateAsync({ ...(team && { team }), name: n, title, content });
      else await update.mutateAsync({ id: template.id, body: { name: n, title, content } });
      onClose();
    } catch (err) {
      const r = saveError(err, template ? 'save' : 'create');
      if (r.field) {
        setErrors({ [r.field]: r.text });
        document.getElementById(`dtpl-${r.field}`)?.focus();
      } else setBanner(r.text);
    }
  }

  const err = (f: DocumentTemplateField) =>
    errors[f] && (
      <span id={`dtpl-${f}-error`} className={settings.fieldError} aria-live="polite">
        {errors[f]}
      </span>
    );
  const attrs = (f: DocumentTemplateField) => ({
    id: `dtpl-${f}`,
    'aria-invalid': !!errors[f],
    'aria-describedby': errors[f] ? `dtpl-${f}-error` : undefined,
    autoComplete: 'off',
  });

  return (
    <Dialog
      className={styles.touch}
      title={template ? `Edit ${template.name}` : 'Create a document template'}
      width={560}
      onClose={onClose}
    >
      <form onSubmit={(e) => void submit(e)} noValidate>
        <div className={ui.field}>
          <label htmlFor="dtpl-scope">Scope</label>
          <select
            id="dtpl-scope"
            className={ui.select}
            value={team}
            disabled={!!template}
            onChange={(e) => setTeam(e.target.value)}
          >
            <option value="">Whole org</option>
            {(teams.data ?? []).map((t) => (
              <option key={t.id} value={t.key}>
                {t.key} {t.name}
              </option>
            ))}
          </select>
        </div>
        <div className={ui.field}>
          <label htmlFor="dtpl-name">Name</label>
          <input
            {...attrs('name')}
            className={ui.input}
            value={name}
            onChange={(e) => setName(e.target.value)}
            data-autofocus
          />
          {err('name')}
        </div>
        <div className={ui.field}>
          <label htmlFor="dtpl-title">Title the dialog starts with</label>
          <input
            {...attrs('title')}
            className={ui.input}
            value={title}
            onChange={(e) => setTitle(e.target.value)}
          />
          {err('title')}
        </div>
        <div className={ui.field}>
          <label htmlFor="dtpl-content">Content (markdown)</label>
          <textarea
            {...attrs('content')}
            className={ui.input}
            rows={8}
            value={content}
            onChange={(e) => setContent(e.target.value)}
          />
          {err('content')}
        </div>
        {banner && (
          <p role="alert" className={`${ui.banner} ${ui.errorBanner}`}>
            {banner}
          </p>
        )}
        <div className={styles.footer}>
          <button type="button" className={`${ui.btn} ${ui.ghost}`} onClick={onClose}>
            Cancel
          </button>
          <button type="submit" className={`${ui.btn} ${ui.primary}`} disabled={pending}>
            {pending ? 'Saving…' : template ? 'Save' : 'Create template'}
          </button>
        </div>
      </form>
    </Dialog>
  );
}

function DeleteTemplateDialog({ template, onClose }: { template: DocumentTemplate; onClose: () => void }) {
  const del = useDeleteDocumentTemplate();
  const [error, setError] = useState<string | null>(null);
  return (
    <Dialog className={styles.touch} title={`Delete ${template.name}?`} width={460} onClose={onClose}>
      <p>This deletes the template. Documents that were made from it stay as they are.</p>
      {error && (
        <p role="alert" className={`${ui.banner} ${ui.errorBanner}`}>
          {error}
        </p>
      )}
      <div className={styles.footer}>
        <button type="button" className={`${ui.btn} ${ui.ghost}`} onClick={onClose} data-autofocus>
          Cancel
        </button>
        <button
          type="button"
          className={`${ui.btn} ${ui.danger}`}
          disabled={del.isPending}
          onClick={() =>
            del.mutate(template.id, {
              onSuccess: onClose,
              onError: (e) => setError(actionText(e, 'delete the template')),
            })
          }
        >
          {del.isPending ? 'Deleting…' : 'Delete template'}
        </button>
      </div>
    </Dialog>
  );
}
