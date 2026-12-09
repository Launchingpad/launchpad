import { useMemo, useRef, useState } from 'react';
import { useBulkCreateIssues, useMembers, useTeamStates, useTeams } from '../../api/queries';
import { ApiError, errorMessage } from '../../api/errors';
import { BULK_MAX, TITLE_MAX, lineMessage, parseBulk } from '../../lib/bulkList';
import { PRIORITIES } from '../../lib/priority';
import { uuid } from '../../lib/uuid';
import { Dialog } from '../../ui/Dialog';
import { useToast } from '../../ui/Toast';
import { closeBulkCreate, useBulkCreateOpen, type BulkDefaults } from './bulkCreateStore';
import ui from '../../styles/ui.module.css';

/** LAUN-267 (decisions-T72): paste a list, make one issue per line, in one request. Mounted once, in the Shell. */
export function BulkCreateDialog() {
  const open = useBulkCreateOpen();
  return open ? <Form defaults={open} /> : null;
}

function Form({ defaults }: { defaults: BulkDefaults }) {
  const toast = useToast();
  const teams = useTeams();
  const members = useMembers();
  const mutation = useBulkCreateIssues();
  // The Idempotency-Key belongs to the request body: the same body keeps the key (a network drop, a 5xx or a
  // timeout after the server committed must not make a second batch on the next click); another body, or a 4xx
  // refusal (the server wrote nothing), takes a new one.
  const keyed = useRef<{ body: string; key: string } | null>(null);
  const [text, setText] = useState(defaults.text ?? '');
  const [teamPick, setTeam] = useState((defaults.team ?? '').toUpperCase());
  const team = teams.data?.some((t) => t.key === teamPick) ? teamPick : (teams.data?.[0]?.key ?? '');
  const states = useTeamStates(team || undefined);
  const [state, setState] = useState('');
  const [priority, setPriority] = useState(0);
  const [assignee, setAssignee] = useState('');
  const [error, setError] = useState<string | null>(null);
  const sent = useRef(false);

  const parsed = useMemo(() => parseBulk(text), [text]);
  const lines = parsed.items;
  const tooLong = lines.find((l) => [...l.title].length > TITLE_MAX);
  const problem =
    lines.length === 0
      ? 'Paste or type one issue per line.'
      : lines.length > BULK_MAX
        ? `At most ${BULK_MAX} issues at a time. You have ${lines.length}.`
        : tooLong
          ? `Line ${tooLong.line}: the title is longer than ${TITLE_MAX} characters.`
          : null;

  const submit = (e?: React.FormEvent) => {
    e?.preventDefault();
    if (sent.current || problem || !team) return;
    sent.current = true;
    setError(null);
    const input = {
      team,
      ...(state && { state }),
      ...(priority && { priority }),
      ...(assignee && { assignee }),
      ...(defaults.parent && { parent: defaults.parent }),
      issues: lines.map((l) => ({
        title: l.title,
        ...(l.parentIndex !== undefined && { parentIndex: l.parentIndex }),
      })),
    };
    const body = JSON.stringify(input);
    if (keyed.current?.body !== body) keyed.current = { body, key: uuid() };
    mutation.mutate(
      { idempotencyKey: keyed.current.key, input },
      {
        onSuccess: (r) => {
          closeBulkCreate();
          toast.show(
            `${r.items.length} ${r.items.length === 1 ? 'issue' : 'issues'} created. Bulk-edit the list to change them.`,
          );
        },
        onError: (err) => {
          sent.current = false;
          setError(lineMessage(errorMessage(err), lines));
          // The server keeps a 4xx answer under its key, so a corrected body needs a new key. A network error, a
          // 5xx or an unknown outcome keeps it.
          if (
            err instanceof ApiError &&
            err.status >= 400 &&
            err.status < 500 &&
            err.code !== 'idempotency_in_progress' &&
            err.code !== 'idempotency_outcome_unknown'
          ) {
            keyed.current = null;
          }
        },
      },
    );
  };

  return (
    <Dialog
      title={defaults.parent ? `Create sub-issues of ${defaults.parent}` : 'Create several issues'}
      width={560}
      onClose={closeBulkCreate}
      onKey={(e) => {
        if (e.key === 'Enter' && (e.metaKey || e.ctrlKey)) submit();
      }}
    >
      <form onSubmit={submit}>
        <div className={ui.field}>
          <label htmlFor="bulk-text">One issue per line</label>
          <textarea
            id="bulk-text"
            className={ui.textarea}
            rows={10}
            value={text}
            onChange={(e) => setText(e.target.value)}
            placeholder={'Fix the login page\n- [ ] Write the test\n  Indent a line to make it a sub-issue'}
            data-autofocus
          />
          <p className={ui.hint}>
            {lines.length} {lines.length === 1 ? 'issue' : 'issues'}
            {parsed.nested > 0 && ` (${parsed.nested} ${parsed.nested === 1 ? 'sub-issue' : 'sub-issues'})`}.
            A list marker or checkbox is removed. An indented line becomes a sub-issue of the line above.
            Headings, code blocks and checked lines are left out
            {parsed.checked + parsed.ignored > 0 &&
              ` (${parsed.checked} checked, ${parsed.ignored} other lines skipped)`}
            .
          </p>
        </div>
        <div className={ui.field}>
          <label htmlFor="bulk-team">Team</label>
          <select
            id="bulk-team"
            className={ui.select}
            value={team}
            onChange={(e) => {
              setTeam(e.target.value);
              setState('');
            }}
          >
            {(teams.data ?? []).map((t) => (
              <option key={t.id} value={t.key}>
                {t.name} ({t.key})
              </option>
            ))}
          </select>
        </div>
        <div className={ui.field}>
          <label htmlFor="bulk-state">Status</label>
          <select
            id="bulk-state"
            className={ui.select}
            value={state}
            onChange={(e) => setState(e.target.value)}
          >
            <option value="">Team default</option>
            {(states.data ?? []).map((s) => (
              <option key={s.id} value={s.id}>
                {s.name}
              </option>
            ))}
          </select>
        </div>
        <div className={ui.field}>
          <label htmlFor="bulk-priority">Priority</label>
          <select
            id="bulk-priority"
            className={ui.select}
            value={priority}
            onChange={(e) => setPriority(Number(e.target.value))}
          >
            {PRIORITIES.map((p) => (
              <option key={p.value} value={p.value}>
                {p.label}
              </option>
            ))}
          </select>
        </div>
        <div className={ui.field}>
          <label htmlFor="bulk-assignee">Assignee</label>
          <select
            id="bulk-assignee"
            className={ui.select}
            value={assignee}
            onChange={(e) => setAssignee(e.target.value)}
          >
            <option value="">Unassigned</option>
            {(members.data ?? []).map((m) => (
              <option key={m.id} value={m.username}>
                {m.name}
              </option>
            ))}
          </select>
        </div>
        {(error || (text.trim() && problem)) && (
          <p role="alert" className={`${ui.banner} ${ui.errorBanner}`}>
            {error ?? problem}
          </p>
        )}
        <div style={{ display: 'flex', justifyContent: 'flex-end', gap: 8 }}>
          <button type="button" className={`${ui.btn} ${ui.ghost}`} onClick={closeBulkCreate}>
            Cancel
          </button>
          <button
            type="submit"
            className={`${ui.btn} ${ui.primary}`}
            disabled={!!problem || !team || mutation.isPending}
          >
            {mutation.isPending
              ? 'Creating…'
              : lines.length > 1
                ? `Create ${lines.length} issues`
                : 'Create issue'}
          </button>
        </div>
      </form>
    </Dialog>
  );
}
