import { useMemo, useState, type FormEvent } from 'react';
import { ApiError } from '../../../api/errors';
import {
  useLabels,
  useMembers,
  usePreviewTriageRules,
  useProjects,
  useSaveTriageRules,
  useTeams,
  useTriageRules,
} from '../../../api/queries';
import type { Label, Member, Project, Team, TriageRule, TriageRuleInput } from '../../../api/types';
import { PRIORITIES } from '../../../lib/priority';
import ui from '../../../styles/ui.module.css';
import { EmptyState, Spinner } from '../../../ui/States';
import { FixedError } from '../FixedError';
import { SettingsCard, SettingsPage, SettingsSection } from '../SettingsParts';
import org from '../organisation.module.css';
import styles from './triageRules.module.css';

/**
 * Settings, Triage rules (LAUN-282, decisions-T105): for each team an ordered list of rules. When an issue
 * enters Triage, the first enabled rule whose conditions all hold sets an assignee, a project and a priority
 * and adds labels. Admin only: SettingsLayout keeps everyone else out.
 */

/** One rule as the form edits it: strings for the pickers, so "no change" is the empty string. */
export interface Draft {
  key: string;
  name: string;
  enabled: boolean;
  priorities: number[];
  unassigned: boolean;
  matchProject: string;
  matchLabels: string[];
  assignee: string;
  project: string;
  priority: string;
  addLabels: string[];
  problem: string | null;
}

let seq = 0;
export function blankDraft(): Draft {
  seq += 1;
  return {
    key: `new-${seq}`,
    name: '',
    enabled: true,
    priorities: [],
    unassigned: false,
    matchProject: '',
    matchLabels: [],
    assignee: '',
    project: '',
    priority: '',
    addLabels: [],
    problem: null,
  };
}

export function draftOf(r: TriageRule): Draft {
  return {
    key: r.id,
    name: r.name,
    enabled: r.enabled,
    priorities: r.match.priorities,
    unassigned: r.match.unassigned,
    matchProject: r.match.projectId ?? '',
    matchLabels: r.match.labelIds,
    assignee: r.set.assigneeId ?? '',
    project: r.set.projectId ?? '',
    priority: r.set.priority === null ? '' : String(r.set.priority),
    addLabels: r.set.addLabelIds,
    problem: r.problem,
  };
}

export function inputOf(d: Draft): TriageRuleInput {
  return {
    name: d.name.trim(),
    enabled: d.enabled,
    match: {
      labelIds: d.matchLabels,
      priorities: d.priorities,
      unassigned: d.unassigned,
      projectId: d.matchProject || null,
    },
    set: {
      assigneeId: d.assignee || null,
      projectId: d.project || null,
      priority: d.priority === '' ? null : Number(d.priority),
      addLabelIds: d.addLabels,
    },
  };
}

/** A fixed sentence for a failed save. No server text reaches the screen. */
export function triageErrorText(err: unknown): string {
  if (!(err instanceof ApiError)) return 'Something went wrong. Try again.';
  switch (err.status) {
    case 0:
      return 'Could not reach the server. Check your connection and try again.';
    case 400:
      return 'The server did not accept these rules. Every rule needs a name and one action. A person, label or project may be gone, or the assignee may not see the team. Reload the page and check each rule.';
    case 401:
      return 'You are signed out. Sign in again.';
    case 403:
      return 'You need admin access to change triage rules.';
    case 404:
      return 'The server cannot find the team. Reload the page and try again.';
    case 429:
      return 'Too many requests. Wait a moment and try again.';
    default:
      return 'Could not save the triage rules. Try again.';
  }
}

const PROBLEMS: Record<string, string> = {
  assignee_no_access:
    'The assignee cannot see this team now, so the rule skips the assignee. Choose another person.',
  project_no_access:
    'A project of this rule is not open to this team now, so the rule skips it. Choose another project.',
  no_action:
    'This rule has no action left (a project it set was deleted), so it does nothing. Add an action or remove it.',
  label_archived: 'A label this rule adds is archived, so the rule does not add it. Choose another label.',
};

const SKIP_WORDS: Record<string, string> = {
  assignee_no_access: 'the assignee cannot see the team',
  project_no_access: 'the project is not open to the team',
  label_archived: 'a label is archived',
  milestone_set: 'the issue has a milestone',
  set_by_caller: 'set by the person who made the change',
  already_set: 'already has a value',
  earlier_rule: 'an earlier rule set it',
};

function selected(e: { target: HTMLSelectElement }): string[] {
  return Array.from(e.target.selectedOptions, (o) => o.value);
}

export function TriageRulesPage() {
  const teams = useTeams();
  return (
    <SettingsPage
      title="Triage rules"
      description="When an issue enters Triage, the first rule of its team that matches (or every matching rule, if you choose that) sets an assignee, a project or a priority, and adds labels. Rules run in order. A rule never gives access: an assignee who cannot see the team is skipped. Every change shows in the issue history under the rule's name."
    >
      <div className={org.touch}>
        {teams.isPending ? (
          <Spinner label="Loading the teams" />
        ) : teams.isError ? (
          <FixedError
            title="Could not load the teams"
            error={teams.error}
            onRetry={() => void teams.refetch()}
          />
        ) : teams.data.length === 0 ? (
          <EmptyState title="No teams">Create a team first.</EmptyState>
        ) : (
          teams.data.map((t) => <TeamRules key={t.id} team={t} />)
        )}
      </div>
    </SettingsPage>
  );
}

function TeamRules({ team }: { team: Team }) {
  const rules = useTriageRules(team.key);
  const labels = useLabels(team.key);
  const projects = useProjects(team.key);
  const members = useMembers();
  // Kept here, not in the form: a save gives a new server answer, which starts the form again.
  const [ok, setOk] = useState('');
  return (
    <SettingsSection title={`${team.name} (${team.key})`}>
      {rules.isPending || labels.isPending || projects.isPending || members.isPending ? (
        <Spinner label={`Loading the triage rules of ${team.key}`} />
      ) : rules.isError ? (
        <FixedError
          title="Could not load the triage rules"
          error={rules.error}
          onRetry={() => void rules.refetch()}
        />
      ) : labels.isError || projects.isError || members.isError ? (
        <FixedError
          title="Could not load the labels, projects and members"
          error={labels.error ?? projects.error ?? members.error}
          onRetry={() => {
            void labels.refetch();
            void projects.refetch();
            void members.refetch();
          }}
        />
      ) : (
        <RulesForm
          // A new server answer (a save here, or another admin's) starts the form again.
          key={JSON.stringify([rules.data.mode, rules.data.rules])}
          team={team}
          rules={rules.data.rules}
          mode={rules.data.mode}
          labels={labels.data}
          projects={projects.data}
          members={members.data}
          ok={ok}
          setOk={setOk}
        />
      )}
    </SettingsSection>
  );
}

function RulesForm({
  team,
  rules,
  mode: savedMode,
  labels,
  projects,
  members,
  ok,
  setOk,
}: {
  ok: string;
  setOk: (s: string) => void;
  team: Team;
  rules: TriageRule[];
  mode: 'first' | 'all';
  labels: Label[];
  projects: Project[];
  members: Member[];
}) {
  const save = useSaveTriageRules(team.key);
  const preview = usePreviewTriageRules(team.key);
  const [drafts, setDrafts] = useState<Draft[]>(() => rules.map(draftOf));
  const [mode, setMode] = useState<'first' | 'all'>(savedMode);
  const [banner, setBanner] = useState<string | null>(null);
  const [issue, setIssue] = useState('');
  const [result, setResult] = useState('');
  const dirty = useMemo(
    () =>
      mode !== savedMode ||
      JSON.stringify(drafts.map(inputOf)) !== JSON.stringify(rules.map((r) => inputOf(draftOf(r)))),
    [drafts, rules, mode, savedMode],
  );

  const patch = (i: number, p: Partial<Draft>) => {
    setDrafts((ds) => ds.map((d, j) => (j === i ? { ...d, ...p } : d)));
    setBanner(null);
    setOk('');
  };
  const move = (i: number, by: number) => {
    setDrafts((ds) => {
      const next = [...ds];
      const [x] = next.splice(i, 1);
      next.splice(i + by, 0, x!);
      return next;
    });
    setOk('');
  };
  const id = (i: number, f: string) => `tr-${team.key}-${i}-${f}`;

  async function submit(e: FormEvent) {
    e.preventDefault();
    if (save.isPending) return;
    setBanner(null);
    setOk('');
    const bad = drafts.findIndex(
      (d) =>
        d.name.trim() === '' ||
        // A rule that lost its action is sent back as it is; the server accepts it unchanged.
        (d.problem !== 'no_action' &&
          d.assignee === '' &&
          d.project === '' &&
          d.priority === '' &&
          d.addLabels.length === 0),
    );
    if (bad >= 0) {
      setBanner(`Rule ${bad + 1} needs a name and at least one action.`);
      return;
    }
    try {
      await save.mutateAsync({ rules: drafts.map(inputOf), mode });
      setOk('Saved.');
    } catch (err) {
      setBanner(triageErrorText(err));
    }
  }

  async function dryRun(e: FormEvent) {
    e.preventDefault();
    e.preventDefault();
    if (preview.isPending || issue.trim() === '') return;
    setResult('');
    try {
      const r = await preview.mutateAsync(issue.trim());
      if (!r.matched) setResult('No rule matches this issue.');
      else {
        const text = r.rules
          .map((x) => {
            const skipped =
              x.skipped.length > 0
                ? ` Skipped: ${x.skipped.map((s) => `${s.field} (${SKIP_WORDS[s.reason] ?? s.reason})`).join(', ')}.`
                : '';
            return `Rule "${x.ruleName}" matches. It would change: ${x.changes.length > 0 ? x.changes.join(', ') : 'nothing'}.${skipped}`;
          })
          .join(' ');
        setResult(`${text} Nothing was saved. The preview uses the saved rules.`);
      }
    } catch {
      setResult('The preview failed. Check the issue key (it must be an issue of this team) and try again.');
    }
  }

  return (
    <SettingsCard>
      <form onSubmit={(e) => void submit(e)} noValidate aria-label={`${team.key} triage rules`}>
        <label className={styles.field} htmlFor={`tr-${team.key}-mode`}>
          When more than one rule matches
          <select
            id={`tr-${team.key}-mode`}
            className={ui.select}
            value={mode}
            onChange={(e) => {
              setMode(e.target.value === 'all' ? 'all' : 'first');
              setBanner(null);
              setOk('');
            }}
          >
            <option value="first">Run the first matching rule only</option>
            <option value="all">Run every matching rule in order (the first to set a field keeps it)</option>
          </select>
        </label>
        {drafts.length === 0 && (
          <p className={styles.result}>No rules. Issues that enter Triage are left as they are.</p>
        )}
        {drafts.map((d, i) => (
          <fieldset key={d.key} className={styles.rule} aria-label={`Rule ${i + 1}`}>
            <div className={styles.head}>
              <input
                id={id(i, 'name')}
                className={`${ui.input} ${styles.name}`}
                aria-label={`Rule ${i + 1} name`}
                placeholder="Rule name"
                maxLength={80}
                value={d.name}
                onChange={(e) => patch(i, { name: e.target.value })}
              />
              <label className={styles.check}>
                <input
                  type="checkbox"
                  checked={d.enabled}
                  onChange={(e) => patch(i, { enabled: e.target.checked })}
                />
                On
              </label>
              <button
                type="button"
                className={ui.btn}
                aria-label={`Move rule ${i + 1} up`}
                aria-disabled={i === 0 || undefined}
                onClick={() => i > 0 && move(i, -1)}
              >
                Up
              </button>
              <button
                type="button"
                className={ui.btn}
                aria-label={`Move rule ${i + 1} down`}
                aria-disabled={i === drafts.length - 1 || undefined}
                onClick={() => i < drafts.length - 1 && move(i, 1)}
              >
                Down
              </button>
              <button
                type="button"
                className={`${ui.btn} ${ui.danger}`}
                aria-label={`Remove rule ${i + 1}`}
                onClick={() => setDrafts((ds) => ds.filter((_, j) => j !== i))}
              >
                Remove
              </button>
            </div>
            {d.problem && (
              <p className={styles.flag} role="status">
                {PROBLEMS[d.problem] ?? 'This rule has a problem.'}
              </p>
            )}
            <div className={styles.grid}>
              <fieldset className={styles.group}>
                <legend>When the priority is</legend>
                {PRIORITIES.map((p) => (
                  <label key={p.value} className={styles.check}>
                    <input
                      type="checkbox"
                      checked={d.priorities.includes(p.value)}
                      onChange={(e) =>
                        patch(i, {
                          priorities: e.target.checked
                            ? [...d.priorities, p.value]
                            : d.priorities.filter((x) => x !== p.value),
                        })
                      }
                    />
                    {p.label}
                  </label>
                ))}
              </fieldset>
              <label className={styles.check}>
                <input
                  type="checkbox"
                  checked={d.unassigned}
                  onChange={(e) => patch(i, { unassigned: e.target.checked })}
                />
                and the issue has no assignee
              </label>
              <label className={styles.field} htmlFor={id(i, 'mproject')}>
                and the project is
                <select
                  id={id(i, 'mproject')}
                  className={ui.select}
                  value={d.matchProject}
                  onChange={(e) => patch(i, { matchProject: e.target.value })}
                >
                  <option value="">Any</option>
                  {projects.map((p) => (
                    <option key={p.id} value={p.id}>
                      {p.name}
                    </option>
                  ))}
                </select>
              </label>
              <label className={styles.field} htmlFor={id(i, 'mlabels')}>
                and it has one of these labels
                <select
                  id={id(i, 'mlabels')}
                  multiple
                  className={`${ui.select} ${styles.multi}`}
                  value={d.matchLabels}
                  onChange={(e) => patch(i, { matchLabels: selected(e) })}
                >
                  {labels.map((l) => (
                    <option key={l.id} value={l.id}>
                      {l.name}
                    </option>
                  ))}
                </select>
              </label>
            </div>
            <div className={styles.grid}>
              <label className={styles.field} htmlFor={id(i, 'assignee')}>
                Then assign to
                <select
                  id={id(i, 'assignee')}
                  className={ui.select}
                  value={d.assignee}
                  onChange={(e) => patch(i, { assignee: e.target.value })}
                >
                  <option value="">No change</option>
                  {members.map((m) => (
                    <option key={m.id} value={m.id}>
                      {m.name}
                      {m.isAgent ? ' (agent)' : ''}
                    </option>
                  ))}
                </select>
              </label>
              <label className={styles.field} htmlFor={id(i, 'project')}>
                set the project to
                <select
                  id={id(i, 'project')}
                  className={ui.select}
                  value={d.project}
                  onChange={(e) => patch(i, { project: e.target.value })}
                >
                  <option value="">No change</option>
                  {projects.map((p) => (
                    <option key={p.id} value={p.id}>
                      {p.name}
                    </option>
                  ))}
                </select>
              </label>
              <label className={styles.field} htmlFor={id(i, 'priority')}>
                set the priority to
                <select
                  id={id(i, 'priority')}
                  className={ui.select}
                  value={d.priority}
                  onChange={(e) => patch(i, { priority: e.target.value })}
                >
                  <option value="">No change</option>
                  {PRIORITIES.map((p) => (
                    <option key={p.value} value={String(p.value)}>
                      {p.label}
                    </option>
                  ))}
                </select>
              </label>
              <label className={styles.field} htmlFor={id(i, 'add')}>
                add these labels
                <select
                  id={id(i, 'add')}
                  multiple
                  className={`${ui.select} ${styles.multi}`}
                  value={d.addLabels}
                  onChange={(e) => patch(i, { addLabels: selected(e) })}
                >
                  {labels.map((l) => (
                    <option key={l.id} value={l.id}>
                      {l.name}
                    </option>
                  ))}
                </select>
              </label>
            </div>
          </fieldset>
        ))}
        <div className={styles.footer}>
          <div className={org.actions}>
            <button
              type="button"
              className={ui.btn}
              aria-disabled={drafts.length >= 20 || undefined}
              onClick={() => drafts.length < 20 && setDrafts((ds) => [...ds, blankDraft()])}
            >
              Add rule
            </button>
          </div>
          {banner && (
            <p role="alert" className={org.problem}>
              {banner}
            </p>
          )}
          <div className={org.actions}>
            <button
              type="submit"
              className={`${ui.btn} ${ui.primary}`}
              aria-disabled={save.isPending || !dirty || undefined}
            >
              {save.isPending ? 'Saving' : 'Save'}
            </button>
            <p role="status" className={org.ok}>
              {ok}
            </p>
          </div>
        </div>
      </form>
      {/* Its own form, outside the rules form: Enter in this box runs the dry run and never saves the rules. */}
      <form
        className={styles.footer}
        onSubmit={(e) => void dryRun(e)}
        noValidate
        aria-label={`${team.key} preview`}
      >
        <div className={styles.preview}>
          <input
            className={ui.input}
            aria-label={`${team.key} preview issue`}
            placeholder={`${team.key}-12`}
            value={issue}
            onChange={(e) => setIssue(e.target.value)}
          />
          <button
            type="submit"
            className={ui.btn}
            aria-disabled={preview.isPending || issue.trim() === '' || undefined}
          >
            Preview
          </button>
        </div>
        <p role="status" className={styles.result}>
          {result}
        </p>
      </form>
    </SettingsCard>
  );
}
