import { useMemo, useRef, useState, type FormEvent } from 'react';
import { ApiError } from '../../api/errors';
import {
  INITIATIVE_STATUSES,
  INITIATIVE_STATUS_LABEL,
  useCreateInitiative,
  useInitiatives,
  useUpdateInitiative,
  type CreateInitiativeInput,
  type Initiative,
  type InitiativeStatus,
  type UpdateInitiativeInput,
} from '../../api/initiatives';
import { useProjectLabels } from '../../api/projectLabels';
import { useMembers, useTeams } from '../../api/queries';
import { uuid } from '../../lib/uuid';
import { Dialog } from '../../ui/Dialog';
import ui from '../../styles/ui.module.css';
import { looksLikeOneEmoji } from '../projects/ProjectEmojiField';
import { replacesKey } from '../projects/ProjectFormDialog';
import { initiativeError, parentOptions } from './initiativeText';
import styles from './initiatives.module.css';

const DAY = /^\d{4}-\d{2}-\d{2}$/;

/**
 * Create (`initiative` absent) or edit an initiative (LAUN-271). Admin only: the page shows no button to others.
 * Edit sends only the fields that changed, with the `version` the person opened. Project links and resources are
 * changed on the page, not here. `parentId` presets the parent of a new sub-initiative (LAUN-273); an edit that
 * leaves the parent alone never sends it, so a parent this person cannot see is kept.
 */
export function InitiativeFormDialog({
  initiative,
  parentId,
  onClose,
  onSaved,
}: {
  initiative?: Initiative;
  parentId?: string;
  onClose: () => void;
  onSaved?: (i: Initiative) => void;
}) {
  const create = useCreateInitiative();
  const update = useUpdateInitiative(initiative?.id ?? '');
  const members = useMembers();
  const teams = useTeams();
  const labels = useProjectLabels();
  const all = useInitiatives(true);
  const [name, setName] = useState(initiative?.name ?? '');
  const [emoji, setEmoji] = useState(initiative?.emoji ?? '');
  const [description, setDescription] = useState(initiative?.description ?? '');
  const [content, setContent] = useState(initiative?.content ?? '');
  const [status, setStatus] = useState<InitiativeStatus>(initiative?.status ?? 'planned');
  const [owner, setOwner] = useState(initiative?.owner?.username ?? '');
  const [team, setTeam] = useState(initiative?.team?.key ?? '');
  const [target, setTarget] = useState(initiative?.targetDate ?? '');
  const [labelIds, setLabelIds] = useState<string[]>(initiative?.labels.map((l) => l.id) ?? []);
  const [parent, setParent] = useState(initiative?.parentId ?? parentId ?? '');
  const [error, setError] = useState<string | null>(null);
  // One key per attempt; a retry after a lost answer repeats it, a refused body gets a new one (create only).
  const key = useRef(uuid());
  const busy = create.isPending || update.isPending;
  // The parents this initiative may take (not itself, not below it, not too deep); the current one is always kept.
  const parents = useMemo(() => {
    const list = all.data ?? [];
    const opts = parentOptions(list, initiative?.id);
    const cur = parent ? list.find((x) => x.id === parent) : undefined;
    return cur && !opts.some((o) => o.id === cur.id) ? [cur, ...opts] : opts;
  }, [all.data, initiative?.id, parent]);

  async function submit(e: FormEvent) {
    e.preventDefault();
    if (busy) return;
    setError(null);
    const n = name.trim();
    if (n.length < 1 || [...n].length > 255) return setError('Enter a name of 1 to 255 characters.');
    const em = emoji.trim();
    if (em && !looksLikeOneEmoji(em)) return setError('Enter exactly one emoji, or leave it empty.');
    if (target && !DAY.test(target)) return setError('Enter the target date as a day.');
    try {
      if (!initiative) {
        const body: CreateInitiativeInput = { name: n, status };
        if (em) body.emoji = em;
        if (description.trim()) body.description = description.trim();
        if (content.trim()) body.content = content;
        if (owner) body.owner = owner;
        if (team) body.team = team;
        if (target) body.targetDate = target;
        if (labelIds.length) body.labelIds = labelIds;
        if (parent) body.parentId = parent;
        const saved = await create.mutateAsync({ body, key: key.current });
        onSaved?.(saved);
      } else {
        const body: UpdateInitiativeInput = { version: initiative.version };
        if (n !== initiative.name) body.name = n;
        if (em !== (initiative.emoji ?? '')) body.emoji = em || null;
        if (description.trim() !== initiative.description) body.description = description.trim() || null;
        if (content !== initiative.content) body.content = content || null;
        if (status !== initiative.status) body.status = status;
        if (owner !== (initiative.owner?.username ?? '')) body.owner = owner || null;
        if (team !== (initiative.team?.key ?? '')) body.team = team || null;
        if (target !== (initiative.targetDate ?? '')) body.targetDate = target || null;
        const before = initiative.labels
          .map((l) => l.id)
          .sort()
          .join(',');
        if ([...labelIds].sort().join(',') !== before) body.labelIds = labelIds;
        if (parent !== (initiative.parentId ?? '')) body.parentId = parent || null;
        if (Object.keys(body).length === 1) return onClose();
        const saved = await update.mutateAsync(body);
        onSaved?.(saved);
      }
      onClose();
    } catch (err) {
      if (replacesKey(err)) key.current = uuid();
      if (
        err instanceof ApiError &&
        err.status === 409 &&
        err.code !== 'version_conflict' &&
        parent !== (initiative?.parentId ?? '')
      ) {
        setError(
          'This parent is not possible: initiatives nest at most 5 levels, and one cannot sit under itself or under its own sub-initiatives. Choose another parent.',
        );
      } else {
        setError(initiativeError(err));
      }
    }
  }

  const toggle = (id: string) =>
    setLabelIds((cur) => (cur.includes(id) ? cur.filter((x) => x !== id) : [...cur, id]));

  return (
    <Dialog title={initiative ? 'Edit initiative' : 'New initiative'} width={560} onClose={onClose}>
      <form
        onSubmit={(e) => void submit(e)}
        noValidate
        aria-label={initiative ? 'Edit initiative' : 'New initiative'}
      >
        {error && (
          <p role="alert" className={`${ui.banner} ${ui.errorBanner}`}>
            {error}
          </p>
        )}
        <div className={ui.field}>
          <label htmlFor="init-name">Name</label>
          <input
            id="init-name"
            className={ui.input}
            value={name}
            onChange={(e) => setName(e.target.value)}
            autoComplete="off"
            data-autofocus
          />
        </div>
        <div className={ui.field}>
          <label htmlFor="init-emoji">Emoji</label>
          <input
            id="init-emoji"
            className={ui.input}
            value={emoji}
            onChange={(e) => setEmoji(e.target.value)}
            autoComplete="off"
            placeholder="One emoji, optional"
          />
        </div>
        <div className={ui.field}>
          <label htmlFor="init-description">Short description</label>
          <input
            id="init-description"
            className={ui.input}
            value={description}
            onChange={(e) => setDescription(e.target.value)}
            autoComplete="off"
          />
        </div>
        <div className={ui.field}>
          <label htmlFor="init-content">Details (markdown)</label>
          <textarea
            id="init-content"
            className={ui.textarea}
            rows={5}
            value={content}
            onChange={(e) => setContent(e.target.value)}
          />
        </div>
        <div className={ui.field}>
          <label htmlFor="init-status">Status</label>
          <select
            id="init-status"
            className={ui.select}
            value={status}
            onChange={(e) => setStatus(e.target.value as InitiativeStatus)}
          >
            {INITIATIVE_STATUSES.map((s) => (
              <option key={s} value={s}>
                {INITIATIVE_STATUS_LABEL[s]}
              </option>
            ))}
          </select>
        </div>
        <div className={ui.field}>
          <label htmlFor="init-owner">Owner</label>
          <select
            id="init-owner"
            className={ui.select}
            value={owner}
            onChange={(e) => setOwner(e.target.value)}
          >
            <option value="">No owner</option>
            {(members.data ?? [])
              .filter((m) => !m.deactivatedAt || m.username === initiative?.owner?.username)
              .map((m) => (
                <option key={m.id} value={m.username}>
                  {m.name}
                </option>
              ))}
          </select>
        </div>
        <div className={ui.field}>
          <label htmlFor="init-team">Lead team</label>
          <select id="init-team" className={ui.select} value={team} onChange={(e) => setTeam(e.target.value)}>
            <option value="">No team (everyone sees it)</option>
            {(teams.data ?? []).map((t) => (
              <option key={t.id} value={t.key}>
                {t.key} {t.name}
              </option>
            ))}
          </select>
          <span className={ui.hint}>Only people who see the lead team see the initiative.</span>
        </div>
        <div className={ui.field}>
          <label htmlFor="init-parent">Parent initiative</label>
          <select
            id="init-parent"
            className={ui.select}
            value={parent}
            onChange={(e) => setParent(e.target.value)}
          >
            <option value="">No parent (top level)</option>
            {parents.map((p) => (
              <option key={p.id} value={p.id}>
                {p.name}
              </option>
            ))}
          </select>
          <span className={ui.hint}>
            Initiatives nest up to 5 levels. The projects of a sub-initiative count in its parent.
          </span>
        </div>
        <div className={ui.field}>
          <label htmlFor="init-target">Target date</label>
          <input
            id="init-target"
            type="date"
            className={ui.input}
            value={target}
            onChange={(e) => setTarget(e.target.value)}
          />
        </div>
        {(labels.data ?? []).length > 0 && (
          <fieldset className={ui.field} style={{ border: 0, padding: 0, margin: 0 }}>
            <legend className={ui.label}>Labels</legend>
            <div className={styles.checks}>
              {(labels.data ?? []).map((l) => (
                <label key={l.id} className={styles.check}>
                  <input type="checkbox" checked={labelIds.includes(l.id)} onChange={() => toggle(l.id)} />
                  {l.name}
                </label>
              ))}
            </div>
          </fieldset>
        )}
        <div className={styles.footer}>
          <button type="button" className={`${ui.btn} ${ui.ghost}`} onClick={onClose}>
            Cancel
          </button>
          <button type="submit" className={`${ui.btn} ${ui.primary}`} aria-disabled={busy || undefined}>
            {busy ? 'Saving…' : initiative ? 'Save' : 'Create initiative'}
          </button>
        </div>
      </form>
    </Dialog>
  );
}
