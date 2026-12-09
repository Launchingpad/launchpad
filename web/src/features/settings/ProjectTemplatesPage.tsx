import { useMemo, useRef, useState, type FormEvent } from 'react';
import {
  useCreateProjectTemplate,
  useDeleteProjectTemplate,
  useProjectTemplates,
  useUpdateProjectTemplate,
} from '../../api/projectTemplates';
import { useProjectLabels } from '../../api/projectLabels';
import { useProjectStatuses } from '../../api/projectStatuses';
import { useMembers, useTeams } from '../../api/queries';
import type { ProjectTemplate, ProjectTemplateInput } from '../../api/types';
import { PRIORITIES } from '../../lib/priority';
import ui from '../../styles/ui.module.css';
import { Dialog } from '../../ui/Dialog';
import { EmptyState, SkeletonRows } from '../../ui/States';
import { FixedError } from './FixedError';
import {
  MS_NAME_RULE,
  NAME_RULE,
  ESTIMATE_RULE,
  OFFSET_RULE,
  ORDER_RULE,
  TEAM_IN_USE,
  TITLE_RULE,
  actionText,
  parseOffset,
  saveError,
  templateSummary,
  type ProjectTemplateField,
} from './projectTemplateText';
import styles from './products.module.css';
import settings from './settings.module.css';
import { SettingsCard, SettingsPage } from './SettingsParts';

type Open =
  { kind: 'create' } | { kind: 'edit' | 'delete'; id: string } | { kind: 'copy'; id: string } | null;

/** Settings, Project templates (LAUN-278, decisions-T98). Admin only: SettingsLayout keeps everyone else out. */
export function ProjectTemplatesPage() {
  const templates = useProjectTemplates();
  const [open, setOpen] = useState<Open>(null);
  const current = open && open.kind !== 'create' ? templates.data?.find((t) => t.id === open.id) : undefined;
  const close = () => setOpen(null);
  // The org templates first (the server sorts so), then each team's.
  const groups = useMemo(() => {
    const out: { key: string; title: string; items: ProjectTemplate[] }[] = [];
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
      title="Project templates"
      description="A template starts a new project: description, status, lead, teams, labels, dates, milestones and issues (with sub-issues). Dates are a number of days after the day the project is made. Pick a template in the New project dialog."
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
            title="Could not load project templates"
          />
        ) : groups.length === 0 ? (
          <EmptyState title="No project templates yet">
            <p>Create the first template, then pick it in the New project dialog.</p>
          </EmptyState>
        ) : (
          groups.map((g) => (
            <SettingsCard key={g.key || 'org'}>
              <h2 className={ui.hint} id={`ptpl-group-${g.key || 'org'}`}>
                {g.title}
              </h2>
              <ul className={styles.list} aria-labelledby={`ptpl-group-${g.key || 'org'}`}>
                {g.items.map((t) => (
                  <li key={t.id} className={styles.item}>
                    <div className={styles.text}>
                      <span className={styles.name}>{t.name}</span>
                      <span className={styles.meta}>
                        {templateSummary(t)}
                        {t.description ? `. ${t.description.slice(0, 100)}` : ''}
                      </span>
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
                        className={`${ui.btn} ${ui.ghost}`}
                        aria-label={`Duplicate ${t.name}`}
                        onClick={() => setOpen({ kind: 'copy', id: t.id })}
                      >
                        Duplicate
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
      {open?.kind === 'copy' && current && <DuplicateDialog template={current} onClose={close} />}
      {open?.kind === 'delete' && current && <DeleteTemplateDialog template={current} onClose={close} />}
    </SettingsPage>
  );
}

type Errors = Partial<Record<ProjectTemplateField, string>>;

// A row of the editor keeps the whole stored object, so the fields the editor does not show (an issue's
// description, state, assignee, estimate and labels) survive an edit.
type MsRow = { key: number; name: string; offset: string; description: string; error?: string };
type SubRow = {
  key: number;
  orig: NonNullable<ProjectTemplate['issues'][number]['subIssues']>[number];
  title: string;
};
type IssueRow = {
  key: number;
  orig: ProjectTemplate['issues'][number];
  title: string;
  teamId: string;
  priority: string;
  description: string;
  estimate: string;
  due: string;
  milestoneKey: number | null;
  subs: SubRow[];
  error?: string;
};

function initialRows(t?: ProjectTemplate) {
  let k = 1;
  const ms: MsRow[] = (t?.milestones ?? []).map((m) => ({
    key: k++,
    name: m.name,
    offset: m.targetOffsetDays == null ? '' : String(m.targetOffsetDays),
    description: m.description,
  }));
  const issues: IssueRow[] = (t?.issues ?? []).map((i) => ({
    key: k++,
    orig: i,
    title: i.title,
    teamId: i.teamId,
    priority: i.priority == null ? '' : String(i.priority),
    description: i.description,
    estimate: i.estimate == null ? '' : String(i.estimate),
    due: i.dueOffsetDays == null ? '' : String(i.dueOffsetDays),
    milestoneKey: i.milestoneIndex == null ? null : (ms[i.milestoneIndex]?.key ?? null),
    subs: (i.subIssues ?? []).map((s) => ({ key: k++, orig: s, title: s.title })),
  }));
  return { ms, issues, next: k };
}

/** Create (`template` absent) or edit. The scope is chosen on create and never changes. */
function TemplateFormDialog({ template, onClose }: { template?: ProjectTemplate; onClose: () => void }) {
  const create = useCreateProjectTemplate();
  const update = useUpdateProjectTemplate();
  const teams = useTeams();
  const members = useMembers();
  const statuses = useProjectStatuses();
  const labels = useProjectLabels();
  const init = useRef(initialRows(template));
  const next = useRef(init.current.next);
  const [team, setTeam] = useState(template?.teamKey ?? '');
  const [name, setName] = useState(template?.name ?? '');
  const [description, setDescription] = useState(template?.description ?? '');
  const [content, setContent] = useState(template?.content ?? '');
  const [emoji, setEmoji] = useState(template?.emoji ?? '');
  const [statusId, setStatusId] = useState(template?.statusId ?? '');
  const [leadId, setLeadId] = useState(template?.leadId ?? '');
  const [teamIds, setTeamIds] = useState<string[]>(template?.teamIds ?? []);
  const [labelIds, setLabelIds] = useState<string[]>(template?.labelIds ?? []);
  const [start, setStart] = useState(
    template?.startOffsetDays == null ? '' : String(template.startOffsetDays),
  );
  const [target, setTarget] = useState(
    template?.targetOffsetDays == null ? '' : String(template.targetOffsetDays),
  );
  const [ms, setMs] = useState<MsRow[]>(init.current.ms);
  const [issues, setIssues] = useState<IssueRow[]>(init.current.issues);
  const [errors, setErrors] = useState<Errors>({});
  const [banner, setBanner] = useState<string | null>(null);
  const pending = create.isPending || update.isPending;
  const teamList = teams.data ?? [];
  const scopeId = teamList.find((t) => t.key === team)?.id;
  const issueTeams = teamList.filter((t) => teamIds.includes(t.id));
  // A saved reference can go stale (a member is deactivated, a status is deleted): it stays as a choice to remove.
  const staleLead = !!leadId && !!members.data && !members.data.some((m) => m.id === leadId);

  const patchIssue = (k: number, p: Partial<IssueRow>) =>
    setIssues((cur) => cur.map((i) => (i.key === k ? { ...i, ...p } : i)));

  async function submit(e: FormEvent) {
    e.preventDefault();
    setBanner(null);
    const n = name.trim();
    const found: Errors = {};
    if (n.length < 1 || [...n].length > 100) found.name = NAME_RULE;
    const so = parseOffset(start);
    const to = parseOffset(target);
    if (so === null) found.start = OFFSET_RULE;
    if (to === null) found.target = OFFSET_RULE;
    if (typeof so === 'number' && typeof to === 'number' && to < so) found.target = ORDER_RULE;
    // Row errors.
    let bad = false;
    const msChecked = ms.map((m) => {
      const o = parseOffset(m.offset);
      const error = !m.name.trim() ? MS_NAME_RULE : o === null ? OFFSET_RULE : undefined;
      if (error) bad = true;
      return { ...m, error };
    });
    const issuesChecked = issues.map((i) => {
      const subBad = i.subs.some((s) => !s.title.trim());
      const est = i.estimate.trim();
      const error =
        !i.title.trim() || subBad
          ? TITLE_RULE
          : !teamIds.includes(i.teamId)
            ? TEAM_IN_USE
            : parseOffset(i.due) === null
              ? OFFSET_RULE
              : est !== '' && !(/^\d{1,4}$/.test(est) && Number(est) <= 1000)
                ? ESTIMATE_RULE
                : undefined;
      if (error) bad = true;
      return { ...i, error };
    });
    setErrors(found);
    setMs(msChecked);
    setIssues(issuesChecked);
    const first = (['name', 'start', 'target'] as const).find((f) => found[f]);
    if (first) {
      document.getElementById(`ptpl-${first}`)?.focus();
      return;
    }
    if (bad) return;
    // Milestone positions follow the rows; an issue names its milestone by position.
    const milestones = msChecked.map((m) => {
      const o = parseOffset(m.offset);
      return {
        name: m.name.trim(),
        description: m.description,
        ...(typeof o === 'number' && { targetOffsetDays: o }),
      };
    });
    const indexOf = (key: number | null) => {
      const i = msChecked.findIndex((m) => m.key === key);
      return i < 0 ? undefined : i;
    };
    const issueBody = issuesChecked.map((i) => {
      // A state and labels belong to the issue's team: a moved issue starts clean.
      const moved = i.teamId !== i.orig.teamId;
      const mi = indexOf(i.milestoneKey);
      const due = parseOffset(i.due);
      return {
        ...i.orig,
        teamId: i.teamId,
        title: i.title.trim(),
        priority: i.priority === '' ? undefined : Number(i.priority),
        description: i.description,
        estimate: i.estimate.trim() === '' ? undefined : Number(i.estimate),
        dueOffsetDays: typeof due === 'number' ? due : undefined,
        milestoneIndex: mi,
        ...(moved && { stateId: undefined, labelIds: undefined }),
        subIssues: i.subs.map((s) => ({
          ...s.orig,
          title: s.title.trim(),
          teamId: s.orig.teamId === i.orig.teamId ? i.teamId : s.orig.teamId,
          ...(moved && s.orig.teamId === i.orig.teamId && { stateId: undefined, labelIds: undefined }),
        })),
      };
    });
    const base = {
      name: n,
      description,
      content,
      teamIds,
      labelIds,
      milestones,
      issues: issueBody,
    };
    try {
      if (!template) {
        const body: ProjectTemplateInput = {
          ...base,
          ...(team && { team }),
          ...(statusId && { statusId }),
          ...(leadId && { leadId }),
          ...(emoji.trim() && { emoji: emoji.trim() }),
          ...(typeof so === 'number' && { startOffsetDays: so }),
          ...(typeof to === 'number' && { targetOffsetDays: to }),
          ...(template === undefined && !team && {}),
        };
        await create.mutateAsync(body);
      } else {
        await update.mutateAsync({
          id: template.id,
          body: {
            ...base,
            statusId: statusId || null,
            leadId: leadId || null,
            emoji: emoji.trim() || null,
            startOffsetDays: so ?? null,
            targetOffsetDays: to ?? null,
          },
        });
      }
      onClose();
    } catch (err) {
      const r = saveError(err, template ? 'save' : 'create');
      if (r.field) {
        setErrors({ [r.field]: r.text });
        document.getElementById(`ptpl-${r.field}`)?.focus();
      } else setBanner(r.text);
    }
  }

  const err = (f: ProjectTemplateField) =>
    errors[f] && (
      <span id={`ptpl-${f}-error`} className={settings.fieldError} aria-live="polite">
        {errors[f]}
      </span>
    );
  const attrs = (f: ProjectTemplateField) => ({
    id: `ptpl-${f}`,
    'aria-invalid': !!errors[f],
    'aria-describedby': errors[f] ? `ptpl-${f}-error` : undefined,
    autoComplete: 'off',
  });
  const row = { display: 'flex', gap: 8, alignItems: 'center', flexWrap: 'wrap' } as const;

  return (
    <Dialog
      className={styles.touch}
      title={template ? `Edit ${template.name}` : 'Create a project template'}
      width={680}
      onClose={onClose}
    >
      <form onSubmit={(e) => void submit(e)} noValidate>
        <div className={ui.field}>
          <label htmlFor="ptpl-scope">Scope</label>
          <select
            id="ptpl-scope"
            className={ui.select}
            value={team}
            disabled={!!template}
            onChange={(e) => {
              const key = e.target.value;
              setTeam(key);
              const id = teamList.find((t) => t.key === key)?.id;
              if (id) setTeamIds((cur) => (cur.includes(id) ? cur : [...cur, id]));
            }}
          >
            <option value="">Whole org</option>
            {teamList.map((t) => (
              <option key={t.id} value={t.key}>
                {t.key} {t.name}
              </option>
            ))}
          </select>
        </div>
        <div className={ui.field}>
          <label htmlFor="ptpl-name">Name</label>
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
          <label htmlFor="ptpl-description">Description</label>
          <textarea
            id="ptpl-description"
            className={ui.input}
            rows={3}
            value={description}
            onChange={(e) => setDescription(e.target.value)}
          />
        </div>
        <div className={ui.field}>
          <label htmlFor="ptpl-content">Content</label>
          <textarea
            id="ptpl-content"
            className={ui.input}
            rows={4}
            value={content}
            onChange={(e) => setContent(e.target.value)}
          />
        </div>
        <div className={ui.field}>
          <label htmlFor="ptpl-emoji">Emoji</label>
          <input
            id="ptpl-emoji"
            className={ui.input}
            value={emoji}
            autoComplete="off"
            onChange={(e) => setEmoji(e.target.value)}
          />
        </div>
        <div className={ui.field}>
          <label htmlFor="ptpl-status">Status</label>
          <select
            id="ptpl-status"
            className={ui.select}
            value={statusId}
            onChange={(e) => setStatusId(e.target.value)}
          >
            <option value="">No default</option>
            {(statuses.data ?? []).map((s) => (
              <option key={s.id} value={s.id}>
                {s.name}
              </option>
            ))}
          </select>
        </div>
        <div className={ui.field}>
          <label htmlFor="ptpl-lead">Lead</label>
          <select
            id="ptpl-lead"
            className={ui.select}
            value={leadId}
            onChange={(e) => setLeadId(e.target.value)}
          >
            <option value="">No default</option>
            {staleLead && <option value={leadId}>Unavailable member (remove)</option>}
            {(members.data ?? []).map((m) => (
              <option key={m.id} value={m.id}>
                {m.name}
              </option>
            ))}
          </select>
        </div>
        <fieldset className={ui.field}>
          <legend>Teams</legend>
          {teamList.map((t) => (
            <label key={t.id} style={row}>
              <input
                type="checkbox"
                checked={teamIds.includes(t.id)}
                disabled={t.id === scopeId}
                onChange={(e) =>
                  setTeamIds((cur) => (e.target.checked ? [...cur, t.id] : cur.filter((x) => x !== t.id)))
                }
              />
              {t.key} {t.name}
            </label>
          ))}
        </fieldset>
        <fieldset className={ui.field}>
          <legend>Labels</legend>
          {(labels.data ?? []).length === 0 && <span className={ui.hint}>No project labels to pick.</span>}
          {(labels.data ?? []).map((l) => (
            <label key={l.id} style={row}>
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
        <div style={row}>
          <div className={ui.field}>
            <label htmlFor="ptpl-start">Start (days after creation)</label>
            <input
              {...attrs('start')}
              className={ui.input}
              inputMode="numeric"
              value={start}
              onChange={(e) => setStart(e.target.value)}
            />
            {err('start')}
          </div>
          <div className={ui.field}>
            <label htmlFor="ptpl-target">Target (days after creation)</label>
            <input
              {...attrs('target')}
              className={ui.input}
              inputMode="numeric"
              value={target}
              onChange={(e) => setTarget(e.target.value)}
            />
            {err('target')}
          </div>
        </div>

        <fieldset className={ui.field}>
          <legend>Milestones</legend>
          {ms.map((m, i) => (
            <div key={m.key} style={row}>
              <input
                className={ui.input}
                aria-label={`Milestone ${i + 1} name`}
                placeholder="Milestone name"
                value={m.name}
                onChange={(e) =>
                  setMs((cur) => cur.map((x) => (x.key === m.key ? { ...x, name: e.target.value } : x)))
                }
              />
              <input
                className={ui.input}
                style={{ width: 90 }}
                inputMode="numeric"
                aria-label={`Milestone ${i + 1} target (days after creation)`}
                placeholder="Days"
                value={m.offset}
                onChange={(e) =>
                  setMs((cur) => cur.map((x) => (x.key === m.key ? { ...x, offset: e.target.value } : x)))
                }
              />
              <button
                type="button"
                className={`${ui.btn} ${ui.ghost}`}
                aria-label={`Remove milestone ${i + 1}`}
                onClick={() => {
                  setMs((cur) => cur.filter((x) => x.key !== m.key));
                  setIssues((cur) =>
                    cur.map((x) => (x.milestoneKey === m.key ? { ...x, milestoneKey: null } : x)),
                  );
                }}
              >
                Remove
              </button>
              {m.error && (
                <span role="alert" className={settings.fieldError}>
                  {m.error}
                </span>
              )}
            </div>
          ))}
          <button
            type="button"
            className={`${ui.btn} ${ui.ghost}`}
            onClick={() =>
              setMs((cur) => [...cur, { key: next.current++, name: '', offset: '', description: '' }])
            }
          >
            Add a milestone
          </button>
        </fieldset>

        <fieldset className={ui.field}>
          <legend>Issues</legend>
          {issues.map((i, n) => (
            <div key={i.key} style={{ marginBottom: 12 }}>
              <div style={row}>
                <input
                  className={ui.input}
                  aria-label={`Issue ${n + 1} title`}
                  placeholder="Issue title"
                  value={i.title}
                  onChange={(e) => patchIssue(i.key, { title: e.target.value })}
                />
                <select
                  className={ui.select}
                  aria-label={`Issue ${n + 1} team`}
                  value={i.teamId}
                  onChange={(e) => patchIssue(i.key, { teamId: e.target.value })}
                >
                  {!issueTeams.some((t) => t.id === i.teamId) && (
                    <option value={i.teamId}>Removed team</option>
                  )}
                  {issueTeams.map((t) => (
                    <option key={t.id} value={t.id}>
                      {t.key}
                    </option>
                  ))}
                </select>
                <select
                  className={ui.select}
                  aria-label={`Issue ${n + 1} priority`}
                  value={i.priority}
                  onChange={(e) => patchIssue(i.key, { priority: e.target.value })}
                >
                  <option value="">No priority</option>
                  {PRIORITIES.filter((p) => p.value !== 0).map((p) => (
                    <option key={p.value} value={p.value}>
                      {p.label}
                    </option>
                  ))}
                </select>
                <select
                  className={ui.select}
                  aria-label={`Issue ${n + 1} milestone`}
                  value={i.milestoneKey ?? ''}
                  onChange={(e) =>
                    patchIssue(i.key, { milestoneKey: e.target.value === '' ? null : Number(e.target.value) })
                  }
                >
                  <option value="">No milestone</option>
                  {ms.map((m, mi) => (
                    <option key={m.key} value={m.key}>
                      {m.name.trim() || `Milestone ${mi + 1}`}
                    </option>
                  ))}
                </select>
                <button
                  type="button"
                  className={`${ui.btn} ${ui.ghost}`}
                  aria-label={`Remove issue ${n + 1}`}
                  onClick={() => setIssues((cur) => cur.filter((x) => x.key !== i.key))}
                >
                  Remove
                </button>
              </div>
              <div style={{ ...row, marginTop: 4 }}>
                <input
                  className={ui.input}
                  aria-label={`Issue ${n + 1} estimate`}
                  placeholder="Estimate"
                  inputMode="numeric"
                  value={i.estimate}
                  onChange={(e) => patchIssue(i.key, { estimate: e.target.value })}
                />
                <input
                  className={ui.input}
                  aria-label={`Issue ${n + 1} due in days`}
                  placeholder="Due after N days"
                  inputMode="numeric"
                  value={i.due}
                  onChange={(e) => patchIssue(i.key, { due: e.target.value })}
                />
              </div>
              <textarea
                className={ui.input}
                rows={2}
                aria-label={`Issue ${n + 1} description`}
                placeholder="Issue description"
                value={i.description}
                onChange={(e) => patchIssue(i.key, { description: e.target.value })}
              />
              {i.subs.map((s, si) => (
                <div key={s.key} style={{ ...row, marginLeft: 24 }}>
                  <input
                    className={ui.input}
                    aria-label={`Issue ${n + 1} sub-issue ${si + 1} title`}
                    placeholder="Sub-issue title"
                    value={s.title}
                    onChange={(e) =>
                      patchIssue(i.key, {
                        subs: i.subs.map((x) => (x.key === s.key ? { ...x, title: e.target.value } : x)),
                      })
                    }
                  />
                  <button
                    type="button"
                    className={`${ui.btn} ${ui.ghost}`}
                    aria-label={`Remove issue ${n + 1} sub-issue ${si + 1}`}
                    onClick={() => patchIssue(i.key, { subs: i.subs.filter((x) => x.key !== s.key) })}
                  >
                    Remove
                  </button>
                </div>
              ))}
              <button
                type="button"
                className={`${ui.btn} ${ui.ghost}`}
                style={{ marginLeft: 24 }}
                onClick={() =>
                  patchIssue(i.key, {
                    subs: [
                      ...i.subs,
                      {
                        key: next.current++,
                        orig: { teamId: i.teamId, title: '', description: '' },
                        title: '',
                      },
                    ],
                  })
                }
              >
                Add a sub-issue to issue {n + 1}
              </button>
              {i.error && (
                <span role="alert" className={settings.fieldError}>
                  {i.error}
                </span>
              )}
            </div>
          ))}
          <button
            type="button"
            className={`${ui.btn} ${ui.ghost}`}
            disabled={issueTeams.length === 0}
            onClick={() =>
              setIssues((cur) => [
                ...cur,
                {
                  key: next.current++,
                  orig: { teamId: issueTeams[0]!.id, title: '', description: '' },
                  title: '',
                  teamId: issueTeams[0]!.id,
                  priority: '',
                  description: '',
                  estimate: '',
                  due: '',
                  milestoneKey: null,
                  subs: [],
                },
              ])
            }
          >
            Add an issue
          </button>
          {issueTeams.length === 0 && (
            <span className={ui.hint}>Choose a team first: an issue belongs to one.</span>
          )}
        </fieldset>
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

/** Duplicate: the web posts a copy named "<name> (copy)" in the same scope (no route; decisions-T98 #19). */
function DuplicateDialog({ template, onClose }: { template: ProjectTemplate; onClose: () => void }) {
  const create = useCreateProjectTemplate();
  const [name, setName] = useState(`${template.name} (copy)`.slice(0, 100));
  const [error, setError] = useState<string | null>(null);
  const t = template;
  async function submit(e: FormEvent) {
    e.preventDefault();
    setError(null);
    const n = name.trim();
    if (n.length < 1 || [...n].length > 100) {
      setError(NAME_RULE);
      return;
    }
    try {
      await create.mutateAsync({
        ...(t.teamKey && { team: t.teamKey }),
        name: n,
        description: t.description,
        content: t.content,
        ...(t.emoji && { emoji: t.emoji }),
        ...(t.statusId && { statusId: t.statusId }),
        ...(t.leadId && { leadId: t.leadId }),
        ...(t.startOffsetDays != null && { startOffsetDays: t.startOffsetDays }),
        ...(t.targetOffsetDays != null && { targetOffsetDays: t.targetOffsetDays }),
        teamIds: t.teamIds,
        labelIds: t.labelIds,
        milestones: t.milestones,
        issues: t.issues,
      });
      onClose();
    } catch (err) {
      setError(saveError(err, 'duplicate').text);
    }
  }
  return (
    <Dialog className={styles.touch} title={`Duplicate ${template.name}`} width={460} onClose={onClose}>
      <form onSubmit={(e) => void submit(e)} noValidate>
        <div className={ui.field}>
          <label htmlFor="ptpl-copy-name">Name of the copy</label>
          <input
            id="ptpl-copy-name"
            className={ui.input}
            value={name}
            onChange={(e) => setName(e.target.value)}
            autoComplete="off"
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
          <button type="submit" className={`${ui.btn} ${ui.primary}`} disabled={create.isPending}>
            {create.isPending ? 'Copying…' : 'Duplicate template'}
          </button>
        </div>
      </form>
    </Dialog>
  );
}

function DeleteTemplateDialog({ template, onClose }: { template: ProjectTemplate; onClose: () => void }) {
  const del = useDeleteProjectTemplate();
  const [error, setError] = useState<string | null>(null);
  return (
    <Dialog className={styles.touch} title={`Delete ${template.name}?`} width={460} onClose={onClose}>
      <p>This deletes the template. Projects that were made from it stay as they are.</p>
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
