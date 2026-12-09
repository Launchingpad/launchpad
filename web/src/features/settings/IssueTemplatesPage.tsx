import { useMemo, useState, type FormEvent } from 'react';
import {
  useCreateIssueTemplate,
  useDeleteIssueTemplate,
  useIssueTemplates,
  useUpdateIssueTemplate,
} from '../../api/issueTemplates';
import { useLabels, useMembers, useTeamStates, useTeams } from '../../api/queries';
import type { IssueTemplate } from '../../api/types';
import { PRIORITIES } from '../../lib/priority';
import ui from '../../styles/ui.module.css';
import { Dialog } from '../../ui/Dialog';
import { EmptyState, SkeletonRows } from '../../ui/States';
import { useAllProjects } from '../projects/queries';
import { FixedError } from './FixedError';
import {
  DESCRIPTION_RULE,
  ESTIMATE_RULE,
  NAME_RULE,
  TITLE_RULE,
  actionText,
  saveError,
  type IssueTemplateField,
} from './issueTemplateText';
import styles from './products.module.css';
import settings from './settings.module.css';
import { SettingsCard, SettingsPage } from './SettingsParts';

type Open = { kind: 'create' } | { kind: 'edit' | 'delete'; id: string } | null;

/** Settings, Issue templates (LAUN-255, decisions-T79). Admin only: SettingsLayout keeps everyone else out. */
export function IssueTemplatesPage() {
  const templates = useIssueTemplates();
  const [open, setOpen] = useState<Open>(null);
  const current = open && open.kind !== 'create' ? templates.data?.find((t) => t.id === open.id) : undefined;
  const close = () => setOpen(null);
  // The org templates first (the server sorts so), then each team's.
  const groups = useMemo(() => {
    const out: { key: string; title: string; items: IssueTemplate[] }[] = [];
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
      title="Issue templates"
      description="A template fills in a new issue: description, priority, estimate, assignee, project, labels and, for a team template, status. A template for the whole org has no status or team label. Each team can have one default template, which the New issue dialog starts from."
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
            title="Could not load issue templates"
          />
        ) : groups.length === 0 ? (
          <EmptyState title="No issue templates yet">
            <p>Create the first template, then pick it in the New issue dialog.</p>
          </EmptyState>
        ) : (
          groups.map((g) => (
            <SettingsCard key={g.key || 'org'}>
              <h2 className={settings.fieldHint} id={`tpl-group-${g.key || 'org'}`}>
                {g.title}
              </h2>
              <ul className={styles.list} aria-labelledby={`tpl-group-${g.key || 'org'}`}>
                {g.items.map((t) => (
                  <li key={t.id} className={styles.item}>
                    <div className={styles.text}>
                      <span className={styles.name}>
                        {t.name}
                        {t.isDefault && <span className={styles.tag}>Default</span>}
                      </span>
                      {t.description && <span className={styles.meta}>{t.description.slice(0, 120)}</span>}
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

type Errors = Partial<Record<IssueTemplateField, string>>;

/** Create (`template` absent) or edit. The scope is chosen on create and never changes. */
function TemplateFormDialog({ template, onClose }: { template?: IssueTemplate; onClose: () => void }) {
  const create = useCreateIssueTemplate();
  const update = useUpdateIssueTemplate();
  const teams = useTeams();
  const members = useMembers();
  const projects = useAllProjects();
  const [team, setTeam] = useState(template?.teamKey ?? '');
  const states = useTeamStates(team || undefined);
  const allLabels = useLabels(team || undefined);
  const [name, setName] = useState(template?.name ?? '');
  const [title, setTitle] = useState(template?.title ?? '');
  const [description, setDescription] = useState(template?.description ?? '');
  const [priority, setPriority] = useState(template?.priority == null ? '' : String(template.priority));
  const [estimate, setEstimate] = useState(template?.estimate == null ? '' : String(template.estimate));
  const [assignee, setAssignee] = useState(template?.assigneeId ?? '');
  const [project, setProject] = useState(template?.projectId ?? '');
  const [stateId, setStateId] = useState(template?.stateId ?? '');
  const [labelIds, setLabelIds] = useState<string[]>(template?.labelIds ?? []);
  const [subIds, setSubIds] = useState<string[]>(template?.subTemplateIds ?? []);
  const allTemplates = useIssueTemplates();
  const [isDefault, setIsDefault] = useState(template?.isDefault ?? false);
  const [errors, setErrors] = useState<Errors>({});
  const [banner, setBanner] = useState<string | null>(null);
  const pending = create.isPending || update.isPending;
  // An org template has no team label; a team template takes the org labels and its team's.
  const labelOptions = (allLabels.data ?? []).filter((l) => (team ? true : !l.teamId));
  const stateOptions = states.data ?? [];
  // A saved reference can go stale (a user is deactivated, a state or label is archived, a project is closed).
  // It stays in the form as a choice that can be removed, so the template can still be saved (decisions-T79).
  const stale = {
    assignee: !!assignee && !!members.data && !members.data.some((m) => m.id === assignee),
    project: !!project && !!projects.data && !projects.data.some((p) => p.id === project),
    state: !!stateId && !!states.data && !stateOptions.some((x) => x.id === stateId),
  };
  // LAUN-360 (decisions-T112): the templates a create can make as sub-issues. An org template lists org templates;
  // a team template lists org templates and its team's. A candidate has a title and no sub-issue templates of its own.
  const subOptions = (allTemplates.data ?? []).filter(
    (t) =>
      t.id !== template?.id &&
      (!t.teamKey || t.teamKey === team) &&
      t.title.trim() !== '' &&
      t.subTemplateIds.length === 0,
  );
  const staleSubs = subIds.filter((id) => !!allTemplates.data && !subOptions.some((t) => t.id === id));
  const staleLabels = labelIds.filter((id) => !!allLabels.data && !labelOptions.some((l) => l.id === id));

  async function submit(e: FormEvent) {
    e.preventDefault();
    setBanner(null);
    const n = name.trim();
    const found: Errors = {};
    if (n.length < 1 || [...n].length > 100) found.name = NAME_RULE;
    if ([...title].length > 500) found.title = TITLE_RULE;
    if ([...description].length > 20000) found.description = DESCRIPTION_RULE;
    const est = estimate.trim();
    if (est !== '' && !(/^\d+$/.test(est) && Number(est) <= 1000)) found.estimate = ESTIMATE_RULE;
    setErrors(found);
    const first = (['name', 'title', 'estimate', 'description'] as const).find((f) => found[f]);
    if (first) {
      document.getElementById(`tpl-${first}`)?.focus();
      return;
    }
    const body = {
      name: n,
      title,
      description,
      priority: priority === '' ? null : Number(priority),
      estimate: est === '' ? null : Number(est),
      assigneeId: assignee || null,
      projectId: project || null,
      labelIds,
      subTemplateIds: subIds,
      isDefault: team ? isDefault : false,
      ...(team ? { stateId: stateId || null } : {}),
    };
    try {
      if (!template) {
        // On create an absent field is "no default": send only what is set.
        await create.mutateAsync({
          ...(team && { team }),
          name: n,
          title,
          description,
          ...(body.priority !== null && { priority: body.priority }),
          ...(body.estimate !== null && { estimate: body.estimate }),
          ...(assignee && { assigneeId: assignee }),
          ...(project && { projectId: project }),
          ...(team && stateId && { stateId }),
          labelIds,
          ...(subIds.length > 0 && { subTemplateIds: subIds }),
          isDefault: body.isDefault,
        });
      } else {
        await update.mutateAsync({ id: template.id, body });
      }
      onClose();
    } catch (err) {
      const r = saveError(err, template ? 'save' : 'create');
      if (r.field) {
        setErrors({ [r.field]: r.text });
        document.getElementById(`tpl-${r.field}`)?.focus();
      } else setBanner(r.text);
    }
  }

  const err = (f: IssueTemplateField) =>
    errors[f] && (
      <span id={`tpl-${f}-error`} className={settings.fieldError} aria-live="polite">
        {errors[f]}
      </span>
    );
  const attrs = (f: IssueTemplateField) => ({
    id: `tpl-${f}`,
    'aria-invalid': !!errors[f],
    'aria-describedby': errors[f] ? `tpl-${f}-error` : undefined,
    autoComplete: 'off',
  });

  return (
    <Dialog
      className={styles.touch}
      title={template ? `Edit ${template.name}` : 'Create an issue template'}
      width={560}
      onClose={onClose}
    >
      <form onSubmit={(e) => void submit(e)} noValidate>
        <div className={ui.field}>
          <label htmlFor="tpl-scope">Scope</label>
          <select
            id="tpl-scope"
            className={ui.select}
            value={team}
            disabled={!!template}
            onChange={(e) => {
              setTeam(e.target.value);
              setStateId('');
              setLabelIds([]);
              setIsDefault(false);
            }}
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
          <label htmlFor="tpl-name">Name</label>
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
          <label htmlFor="tpl-title">Title the dialog starts with</label>
          <input
            {...attrs('title')}
            className={ui.input}
            value={title}
            onChange={(e) => setTitle(e.target.value)}
          />
          {err('title')}
        </div>
        <div className={ui.field}>
          <label htmlFor="tpl-description">Description</label>
          <textarea
            {...attrs('description')}
            className={ui.input}
            rows={5}
            value={description}
            onChange={(e) => setDescription(e.target.value)}
          />
          {err('description')}
        </div>
        <div className={ui.field}>
          <label htmlFor="tpl-priority">Priority</label>
          <select
            id="tpl-priority"
            className={ui.select}
            value={priority}
            onChange={(e) => setPriority(e.target.value)}
          >
            <option value="">No default</option>
            {PRIORITIES.map((p) => (
              <option key={p.value} value={p.value}>
                {p.label}
              </option>
            ))}
          </select>
        </div>
        <div className={ui.field}>
          <label htmlFor="tpl-estimate">Estimate (points)</label>
          <input
            {...attrs('estimate')}
            className={ui.input}
            inputMode="numeric"
            value={estimate}
            onChange={(e) => setEstimate(e.target.value)}
          />
          {err('estimate')}
        </div>
        <div className={ui.field}>
          <label htmlFor="tpl-assignee">Assignee</label>
          <select
            id="tpl-assignee"
            className={ui.select}
            value={assignee}
            onChange={(e) => setAssignee(e.target.value)}
          >
            <option value="">No default</option>
            {stale.assignee && <option value={assignee}>Unavailable member (remove)</option>}
            {(members.data ?? []).map((m) => (
              <option key={m.id} value={m.id}>
                {m.name}
              </option>
            ))}
          </select>
        </div>
        <div className={ui.field}>
          <label htmlFor="tpl-project">Project</label>
          <select
            id="tpl-project"
            className={ui.select}
            value={project}
            onChange={(e) => setProject(e.target.value)}
          >
            <option value="">No default</option>
            {stale.project && <option value={project}>Unavailable project (remove)</option>}
            {(projects.data ?? [])
              .filter((p) => (p.state !== 'completed' && p.state !== 'canceled') || p.id === project)
              .map((p) => (
                <option key={p.id} value={p.id}>
                  {p.name}
                </option>
              ))}
          </select>
        </div>
        {team && (
          <div className={ui.field}>
            <label htmlFor="tpl-state">Status</label>
            <select
              id="tpl-state"
              className={ui.select}
              value={stateId}
              onChange={(e) => setStateId(e.target.value)}
            >
              <option value="">No default</option>
              {stale.state && <option value={stateId}>Unavailable status (remove)</option>}
              {stateOptions.map((s) => (
                <option key={s.id} value={s.id}>
                  {s.name}
                </option>
              ))}
            </select>
          </div>
        )}
        <fieldset className={ui.field}>
          <legend>Labels</legend>
          {labelOptions.length === 0 && staleLabels.length === 0 && (
            <span className={ui.hint}>No labels to pick.</span>
          )}
          {staleLabels.map((id) => (
            <label key={id} style={{ display: 'flex', gap: 8, alignItems: 'center' }}>
              <input
                type="checkbox"
                checked
                onChange={() => setLabelIds((cur) => cur.filter((x) => x !== id))}
              />
              Unavailable label (untick to remove)
            </label>
          ))}
          {labelOptions.map((l) => (
            <label key={l.id} style={{ display: 'flex', gap: 8, alignItems: 'center' }}>
              <input
                type="checkbox"
                checked={labelIds.includes(l.id)}
                onChange={(e) =>
                  setLabelIds((cur) => (e.target.checked ? [...cur, l.id] : cur.filter((x) => x !== l.id)))
                }
              />
              {l.name}
            </label>
          ))}
        </fieldset>
        {(subOptions.length > 0 || staleSubs.length > 0) && (
          <fieldset className={ui.field}>
            <legend>Sub-issue templates</legend>
            <span className={ui.hint}>
              When a new issue is made from this template, one sub-issue is made for each ticked template, in
              the order you tick them (at most 10).
            </span>
            {staleSubs.map((id) => (
              <label key={id} style={{ display: 'flex', gap: 8, alignItems: 'center' }}>
                <input
                  type="checkbox"
                  checked
                  onChange={() => setSubIds((cur) => cur.filter((x) => x !== id))}
                />
                Unavailable template (untick to remove)
              </label>
            ))}
            {subOptions.map((t) => (
              <label key={t.id} style={{ display: 'flex', gap: 8, alignItems: 'center' }}>
                <input
                  type="checkbox"
                  checked={subIds.includes(t.id)}
                  onChange={(e) =>
                    setSubIds((cur) => (e.target.checked ? [...cur, t.id] : cur.filter((x) => x !== t.id)))
                  }
                />
                {t.name}
                <span className={ui.hint}>{t.title}</span>
              </label>
            ))}
          </fieldset>
        )}
        {team && (
          <label style={{ display: 'flex', gap: 8, alignItems: 'center', marginBottom: 12 }}>
            <input type="checkbox" checked={isDefault} onChange={(e) => setIsDefault(e.target.checked)} />
            The New issue dialog starts from this template for team {team}
          </label>
        )}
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

function DeleteTemplateDialog({ template, onClose }: { template: IssueTemplate; onClose: () => void }) {
  const del = useDeleteIssueTemplate();
  const [error, setError] = useState<string | null>(null);
  return (
    <Dialog className={styles.touch} title={`Delete ${template.name}?`} width={460} onClose={onClose}>
      <p>This deletes the template. Issues that were made from it stay as they are.</p>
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
