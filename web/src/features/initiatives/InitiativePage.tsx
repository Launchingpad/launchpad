import { useId, useRef, useState, type FormEvent } from 'react';
import { Link, useNavigate, useParams } from 'react-router-dom';
import {
  INITIATIVE_STATUS_LABEL,
  useCreateInitiativeResource,
  useDeleteInitiative,
  useDeleteInitiativeResource,
  useInitiative,
  useInitiatives,
  useInitiativeProjects,
  useInitiativeResources,
  useUpdateInitiative,
  type Initiative,
} from '../../api/initiatives';
import { ApiError } from '../../api/errors';
import { useOrgSlug } from '../../api/org';
import { usePageTitle } from '../../lib/documentTitle';
import { Markdown } from '../../lib/markdown';
import { uuid } from '../../lib/uuid';
import ui from '../../styles/ui.module.css';
import { Dialog } from '../../ui/Dialog';
import { LabelPill } from '../../ui/LabelPill';
import { EmptyState, ErrorState, Spinner } from '../../ui/States';
import { DocumentList } from '../documents/DocumentList';
import { ProjectProgress } from '../projects/ProjectProgress';
import { ScopedTimeline } from '../projects/ScopedTimeline';
import { formatDay, todayString } from '../projects/projects';
import { useAllProjects } from '../projects/queries';
import { useIsOrgAdmin } from '../settings/access';
import { InitiativeFormDialog } from './InitiativeFormDialog';
import { InitiativeHealth, projectHealthSummary } from './InitiativeHealth';
import { InitiativeUpdates } from './InitiativeUpdates';
import { InitiativeProgress } from './InitiativeProgress';
import { initiativeError, overdue, parentOptions } from './initiativeText';
import styles from './initiatives.module.css';

/** One initiative (LAUN-271): its fields, the projects in it with progress, and its resources. */
export function InitiativePage() {
  const { initiative: id = '' } = useParams();
  const org = useOrgSlug();
  const q = useInitiative(id);
  usePageTitle(q.data?.name ?? 'Initiative');
  if (q.isPending) return <Spinner label="Loading the initiative" />;
  if (q.isError) {
    if (q.error instanceof ApiError && q.error.status === 404) {
      return (
        <EmptyState title="Initiative not found">
          <p>
            It may have been deleted, or you cannot see it.{' '}
            <Link to={`/${org}/initiatives`}>Back to initiatives</Link>
          </p>
        </EmptyState>
      );
    }
    return (
      <ErrorState error={q.error} onRetry={() => void q.refetch()} title="Could not load the initiative" />
    );
  }
  return <Body initiative={q.data} />;
}

function Body({ initiative: i }: { initiative: Initiative }) {
  const org = useOrgSlug();
  const nav = useNavigate();
  const isAdmin = useIsOrgAdmin();
  const update = useUpdateInitiative(i.id);
  const [editing, setEditing] = useState(false);
  const [deleting, setDeleting] = useState(false);
  const [problem, setProblem] = useState<string | null>(null);
  const today = todayString();
  // The whole list names the parent (also an archived one) and gives the sub-initiatives (LAUN-273).
  const all = useInitiatives(true);
  const parent = i.parentId ? all.data?.find((x) => x.id === i.parentId) : undefined;

  async function archive() {
    if (update.isPending) return;
    setProblem(null);
    try {
      await update.mutateAsync({ archived: !i.archivedAt, version: i.version });
    } catch (e) {
      setProblem(initiativeError(e));
    }
  }

  return (
    <div className={styles.page}>
      <div className={styles.head}>
        <h1 className={styles.h1}>
          {i.emoji && <span className={styles.emoji}>{i.emoji} </span>}
          {i.name}
          {i.archivedAt && <span className={styles.muted}> (archived)</span>}
        </h1>
        {isAdmin && (
          <div className={styles.tools}>
            <button type="button" className={`${ui.btn} ${ui.ghost}`} onClick={() => setEditing(true)}>
              Edit
            </button>
            <button
              type="button"
              className={`${ui.btn} ${ui.ghost}`}
              aria-disabled={update.isPending || undefined}
              onClick={() => void archive()}
            >
              {i.archivedAt ? 'Restore' : 'Archive'}
            </button>
            <button type="button" className={`${ui.btn} ${ui.ghost}`} onClick={() => setDeleting(true)}>
              Delete
            </button>
          </div>
        )}
      </div>
      <div className={styles.scroll}>
        <div className={styles.body}>
          <p className={styles.crumbs}>
            <Link to={`/${org}/initiatives`}>All initiatives</Link>
            {i.parentId && (
              <>
                {' / '}
                <Link to={`/${org}/initiatives/${i.parentId}`}>{parent?.name ?? 'Parent initiative'}</Link>
              </>
            )}
          </p>
          {problem && (
            <p role="alert" className={styles.problem}>
              {problem}
            </p>
          )}
          <dl className={styles.props} aria-label="Properties">
            <dt>Status</dt>
            <dd>{INITIATIVE_STATUS_LABEL[i.status]}</dd>
            <dt>Health</dt>
            <dd>
              <InitiativeHealth health={i.health} />
              {i.healthUpdatedAt && (
                <span className={styles.muted}> since {formatDay(i.healthUpdatedAt.slice(0, 10))}</span>
              )}
            </dd>
            <dt>Owner</dt>
            <dd>{i.owner?.name ?? 'No owner'}</dd>
            <dt>Lead team</dt>
            <dd>{i.team ? `${i.team.key} ${i.team.name}` : 'No team'}</dd>
            <dt>Target date</dt>
            <dd className={overdue(i, today) ? styles.overdue : undefined}>
              {i.targetDate ? formatDay(i.targetDate) : 'No target date'}
            </dd>
            <dt>Priority</dt>
            <dd>{i.priorityLabel}</dd>
            <dt>Labels</dt>
            <dd>
              {i.labels.length === 0 ? (
                'No labels'
              ) : (
                <span className={styles.labels}>
                  {i.labels.map((l) => (
                    <LabelPill key={l.id} label={l} />
                  ))}
                </span>
              )}
            </dd>
            <dt>Progress</dt>
            <dd>
              <InitiativeProgress initiative={i} />
            </dd>
            <dt>Projects</dt>
            <dd>
              {projectSummary(i)}
              {i.childCount > 0 && <span className={styles.muted}> (with sub-initiatives)</span>}
            </dd>
            <dt>Active projects</dt>
            <dd>{projectHealthSummary(i.rollup)}</dd>
          </dl>
          {i.description && <p>{i.description}</p>}
          {i.content && <Markdown text={i.content} />}
          <InitiativeUpdates initiative={i} />
          <SubInitiativesSection
            initiative={i}
            children={(all.data ?? []).filter((x) => x.parentId === i.id && !x.archivedAt)}
            isAdmin={isAdmin}
            // Hidden on level 5 (a child would be refused) and on an archived initiative (it is not a parent option).
            canAdd={parentOptions(all.data ?? []).some((x) => x.id === i.id)}
          />
          <ProjectsSection initiative={i} isAdmin={isAdmin} />
          <ResourcesSection initiative={i} isAdmin={isAdmin} />
          <DocumentList parent={{ kind: 'initiative', id: i.id }} parentLabel="this initiative" quietError />
        </div>
      </div>
      {editing && <InitiativeFormDialog initiative={i} onClose={() => setEditing(false)} />}
      {deleting && (
        <DeleteDialog
          initiative={i}
          onClose={() => setDeleting(false)}
          onDeleted={() => nav(`/${org}/initiatives`)}
        />
      )}
    </div>
  );
}

function DeleteDialog({
  initiative,
  onClose,
  onDeleted,
}: {
  initiative: Initiative;
  onClose: () => void;
  onDeleted: () => void;
}) {
  const del = useDeleteInitiative(initiative.id);
  const [error, setError] = useState<string | null>(null);
  return (
    <Dialog title={`Delete ${initiative.name}?`} width={460} onClose={onClose}>
      <p>
        This deletes the initiative, its labels and its resources for good. The projects in it are not
        deleted.
      </p>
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
          aria-disabled={del.isPending || undefined}
          onClick={() => {
            if (del.isPending) return;
            del.mutate(undefined, {
              onSuccess: onDeleted,
              onError: (e) => setError(initiativeError(e, 'delete the initiative')),
            });
          }}
        >
          {del.isPending ? 'Deleting…' : 'Delete initiative'}
        </button>
      </div>
    </Dialog>
  );
}

/** The sub-initiatives of an initiative (LAUN-273), with a button to add one (admin). Setting or clearing a parent is in the edit dialog. */
function SubInitiativesSection({
  initiative: i,
  children: kids,
  isAdmin,
  canAdd,
}: {
  initiative: Initiative;
  children: Initiative[];
  isAdmin: boolean;
  /** False at the deepest level (5): a sub-initiative there would be refused. */
  canAdd: boolean;
}) {
  const org = useOrgSlug();
  const ids = useId();
  const [adding, setAdding] = useState(false);
  if (kids.length === 0 && !isAdmin) return null;
  return (
    <section className={styles.section} aria-labelledby={`${ids}-h`}>
      <h2 id={`${ids}-h`}>Sub-initiatives</h2>
      <div className={styles.card}>
        {kids.length === 0 ? (
          <p className={styles.empty}>No sub-initiatives.</p>
        ) : (
          kids.map((k) => (
            <div key={k.id} className={styles.item}>
              <Link to={`/${org}/initiatives/${k.id}`}>
                {k.emoji && <span className={styles.emoji}>{k.emoji} </span>}
                {k.name}
              </Link>
              <span className={styles.muted}>{INITIATIVE_STATUS_LABEL[k.status]}</span>
              <InitiativeProgress initiative={k} />
            </div>
          ))
        )}
      </div>
      {isAdmin && canAdd && (
        <div>
          <button type="button" className={`${ui.btn} ${ui.ghost}`} onClick={() => setAdding(true)}>
            Add sub-initiative
          </button>
        </div>
      )}
      {adding && <InitiativeFormDialog parentId={i.id} onClose={() => setAdding(false)} />}
    </section>
  );
}

function ProjectsSection({ initiative: i, isAdmin }: { initiative: Initiative; isAdmin: boolean }) {
  const org = useOrgSlug();
  const ids = useId();
  // The links of this initiative itself drive Add and Remove; with sub-initiatives the list can also show theirs.
  const own = useInitiativeProjects(i.id, true);
  const hasKids = i.childCount > 0;
  const [withKids, setWithKids] = useState(true);
  const everything = useInitiativeProjects(i.id, false, hasKids && withKids);
  const projects = hasKids && withKids ? everything : own;
  const all = useAllProjects(isAdmin);
  const update = useUpdateInitiative(i.id);
  const [pick, setPick] = useState('');
  const [timeline, setTimeline] = useState(false);
  const [problem, setProblem] = useState<string | null>(null);
  const linked = new Set((own.data ?? []).map((p) => p.id));
  const options = (all.data ?? []).filter((p) => !linked.has(p.id));

  async function change(body: { addProjectIds?: string[]; removeProjectIds?: string[] }) {
    if (update.isPending) return;
    setProblem(null);
    try {
      await update.mutateAsync(body);
      setPick('');
    } catch (e) {
      setProblem(initiativeError(e, 'change the projects'));
    }
  }

  return (
    <section className={styles.section} aria-labelledby={`${ids}-h`}>
      <h2 id={`${ids}-h`}>Projects</h2>
      {hasKids && (
        <label className={styles.check}>
          <input type="checkbox" checked={withKids} onChange={(e) => setWithKids(e.target.checked)} />
          Include projects of sub-initiatives
        </label>
      )}
      {problem && (
        <p role="alert" className={styles.problem}>
          {problem}
        </p>
      )}
      <div className={styles.card}>
        {projects.isPending ? (
          <Spinner label="Loading the projects" />
        ) : projects.isError ? (
          <ErrorState
            error={projects.error}
            onRetry={() => void projects.refetch()}
            title="Could not load the projects"
          />
        ) : projects.data.length === 0 ? (
          <p className={styles.empty}>No projects yet.</p>
        ) : (
          projects.data.map((p) => (
            <div key={p.id} className={styles.item}>
              <Link to={`/${org}/projects/${p.id}`}>{p.name}</Link>
              <span className={styles.muted}>{p.status.name}</span>
              <ProjectProgress project={p} />
              {!linked.has(p.id) && <span className={styles.muted}>via a sub-initiative</span>}
              {isAdmin && linked.has(p.id) && (
                <button
                  type="button"
                  className={`${ui.btn} ${ui.ghost}`}
                  aria-label={`Remove ${p.name}`}
                  onClick={() => void change({ removeProjectIds: [p.id] })}
                >
                  Remove
                </button>
              )}
            </div>
          ))
        )}
      </div>
      {projects.isSuccess && projects.data.length > 0 && (
        <div>
          <button
            type="button"
            className={`${ui.btn} ${ui.ghost}`}
            aria-expanded={timeline}
            onClick={() => setTimeline((v) => !v)}
          >
            {timeline ? 'Hide timeline' : 'Show timeline'}
          </button>
          {timeline && <ScopedTimeline projects={projects.data} />}
        </div>
      )}
      {isAdmin && (
        <div className={styles.addRow}>
          <label htmlFor={`${ids}-add`} className="sr-only">
            Add a project
          </label>
          <select
            id={`${ids}-add`}
            className={ui.select}
            value={pick}
            onChange={(e) => setPick(e.target.value)}
          >
            <option value="">Add a project…</option>
            {options.map((p) => (
              <option key={p.id} value={p.id}>
                {p.name}
              </option>
            ))}
          </select>
          <button
            type="button"
            className={`${ui.btn} ${ui.primary}`}
            aria-disabled={!pick || update.isPending || undefined}
            onClick={() => pick && void change({ addProjectIds: [pick] })}
          >
            Add project
          </button>
        </div>
      )}
    </section>
  );
}

const SAFE_URL = /^https?:\/\//i;

function ResourcesSection({ initiative: i, isAdmin }: { initiative: Initiative; isAdmin: boolean }) {
  const ids = useId();
  const resources = useInitiativeResources(i.id);
  const create = useCreateInitiativeResource(i.id);
  const del = useDeleteInitiativeResource(i.id);
  const [label, setLabel] = useState('');
  const [url, setUrl] = useState('');
  const [problem, setProblem] = useState<string | null>(null);
  const key = useRef(uuid());

  async function add(e: FormEvent) {
    e.preventDefault();
    if (create.isPending) return;
    setProblem(null);
    const u = url.trim();
    if (!SAFE_URL.test(u)) return setProblem('Enter a link that starts with http:// or https://.');
    if (!label.trim()) return setProblem('Enter a label for the link.');
    try {
      await create.mutateAsync({ body: { label: label.trim(), url: u }, key: key.current });
      key.current = uuid();
      setLabel('');
      setUrl('');
    } catch (err) {
      key.current = uuid();
      setProblem(initiativeError(err, 'add the resource'));
    }
  }

  return (
    <section className={styles.section} aria-labelledby={`${ids}-h`}>
      <h2 id={`${ids}-h`}>Resources</h2>
      {problem && (
        <p role="alert" className={styles.problem}>
          {problem}
        </p>
      )}
      <div className={styles.card}>
        {resources.isPending ? (
          <Spinner label="Loading the resources" />
        ) : resources.isError ? (
          <ErrorState
            error={resources.error}
            onRetry={() => void resources.refetch()}
            title="Could not load the resources"
          />
        ) : resources.data.length === 0 ? (
          <p className={styles.empty}>No resources yet.</p>
        ) : (
          resources.data.map((r) => (
            <div key={r.id} className={styles.item}>
              {r.url ? (
                <a href={r.url} target="_blank" rel="noopener noreferrer">
                  {r.label}
                </a>
              ) : (
                <span>{r.label}</span>
              )}
              {r.document && <span className={styles.muted}>Document: {r.document.title}</span>}
              {isAdmin && (
                <button
                  type="button"
                  className={`${ui.btn} ${ui.ghost}`}
                  aria-label={`Remove ${r.label}`}
                  onClick={() =>
                    del.mutate(r.id, {
                      onError: (e) => setProblem(initiativeError(e, 'remove the resource')),
                    })
                  }
                >
                  Remove
                </button>
              )}
            </div>
          ))
        )}
      </div>
      {isAdmin && (
        <form className={styles.addRow} onSubmit={(e) => void add(e)} noValidate aria-label="Add a resource">
          <label htmlFor={`${ids}-label`} className="sr-only">
            Resource label
          </label>
          <input
            id={`${ids}-label`}
            className={ui.input}
            placeholder="Label"
            value={label}
            onChange={(e) => setLabel(e.target.value)}
            autoComplete="off"
          />
          <label htmlFor={`${ids}-url`} className="sr-only">
            Resource link
          </label>
          <input
            id={`${ids}-url`}
            className={ui.input}
            placeholder="https://example.com"
            value={url}
            onChange={(e) => setUrl(e.target.value)}
            autoComplete="off"
          />
          <button
            type="submit"
            className={`${ui.btn} ${ui.primary}`}
            aria-disabled={create.isPending || undefined}
          >
            Add link
          </button>
        </form>
      )}
    </section>
  );
}

const STATE_WORD: [keyof Initiative['rollup']['states'], string][] = [
  ['started', 'started'],
  ['planned', 'planned'],
  ['backlog', 'backlog'],
  ['paused', 'paused'],
  ['completed', 'completed'],
  ['canceled', 'canceled'],
];

/** "3 projects: 2 started, 1 completed". The counts cover only the projects the caller sees. */
export function projectSummary(i: Pick<Initiative, 'rollup'>): string {
  const n = i.rollup.projectCount;
  if (n === 0) return 'No projects';
  const parts = STATE_WORD.filter(([k]) => i.rollup.states[k] > 0).map(
    ([k, w]) => `${i.rollup.states[k]} ${w}`,
  );
  return `${n} ${n === 1 ? 'project' : 'projects'}${parts.length ? `: ${parts.join(', ')}` : ''}`;
}
