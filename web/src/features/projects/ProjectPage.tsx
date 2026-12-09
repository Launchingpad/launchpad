import { useCallback, useMemo, useState } from 'react';
import { PersonName } from '../../ui/PersonName';
import { Link, useParams, useSearchParams } from 'react-router-dom';
import { useOrgSlug } from '../../api/org';
import { useProject } from '../../api/queries';
import { ApiError } from '../../api/errors';
import type { Project } from '../../api/types';
import { FavoriteStar } from '../favorites/FavoriteStar';
import { usePageTitle } from '../../lib/documentTitle';
import { EmptyState, ErrorState, SkeletonRows } from '../../ui/States';
import { IssueBrowser } from '../issues/IssueBrowser';
import { parseFilters, writeFilters, type IssueFilters } from '../issues/filters';
import { placeKey, useRememberedView } from '../issues/viewPrefs';
import { useUi } from '../shell/ui-context';
import { Logo } from '../../ui/Logo';
import { LabelPill } from '../../ui/LabelPill';
import { DeleteProjectDialog } from './DeleteProjectDialog';
import { SaveAsTemplateDialog } from './SaveAsTemplateDialog';
import { useProjectInitiatives } from '../../api/initiatives';
import { ProjectFormDialog } from './ProjectFormDialog';
import { useIsOrgAdmin } from '../settings/access';
import { ProjectDependencies } from './ProjectDependencies';
import { ProjectFollowButton } from './ProjectFollowButton';
import { ProjectEmojiField } from './ProjectEmojiField';
import { ProjectPriorityField } from './ProjectPriorityField';
import { ProjectLogoField } from './ProjectLogoField';
import { ProjectProgress } from './ProjectProgress';
import { ProjectMembers } from './ProjectMembers';
import { ProjectGraph } from './ProjectGraph';
import { ProjectResources } from './ProjectResources';
import { ProjectUpdates } from './ProjectUpdates';
import { CustomerRequestsBlock } from '../customers/CustomerRequestsBlock';
import { DocumentList } from '../documents/DocumentList';
import docStyles from '../documents/documentsPage.module.css';
import { RemindMe } from '../reminders/RemindMe';
import { isOverdue, todayString } from './projects';
import { useFormatDay } from '../../lib/useFormatDay';
import { MilestoneList } from './MilestoneList';
import ui from '../../styles/ui.module.css';
import issueStyles from '../issues/issues.module.css';
import { ProjectStatusBadge } from './ProjectStatusIcon';
import styles from './projects.module.css';

const UUID = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

/** `/:org/projects/:project` (LAUN-119): the project's facts, its milestones and its issues (the shared issue list). */
export function ProjectPage() {
  const { project = '' } = useParams();
  const valid = UUID.test(project);
  const q = useProject(project, valid);
  const missing =
    !valid || (q.error instanceof ApiError && (q.error.status === 404 || q.error.status === 400));
  usePageTitle(missing ? 'Not found' : q.data?.name);

  if (missing) return <EmptyState title="Project not found" />;
  if (q.isPending) return <SkeletonRows />;
  if (q.isError)
    return <ErrorState error={q.error} onRetry={() => void q.refetch()} title="Could not load project" />;
  return <Body p={q.data} />;
}

function Body({ p }: { p: Project }) {
  const fmtDay = useFormatDay();
  const org = useOrgSlug();
  const [sp, setSp] = useSearchParams();
  const { openCreate } = useUi();
  const [editing, setEditing] = useState(false);
  const [deleting, setDeleting] = useState(false);
  const [savingTemplate, setSavingTemplate] = useState(false);
  const isAdmin = useIsOrgAdmin();
  const keys = useMemo(() => p.teams.map((t) => t.key), [p.teams]);
  const archived = p.archivedAt !== null;
  const open = p.state !== 'completed' && p.state !== 'canceled' && !archived;

  // The project is fixed by the page: a stray ?team= or ?product= in the address is dropped.
  const parsed = useMemo(() => parseFilters(sp), [sp]);
  const write = useCallback(
    (f: IssueFilters) =>
      setSp(writeFilters({ ...f, product: undefined, team: undefined }), { replace: true }),
    [setSp],
  );
  const remembered = useRememberedView(placeKey('project', p.id), sp, parsed, write);
  const filters: IssueFilters = useMemo(
    () => ({ ...remembered.filters, product: undefined, project: undefined, team: undefined }),
    [remembered.filters],
  );
  const extra = useMemo(() => ({ project: p.id }), [p.id]);
  const create = () => openCreate({ firstTeams: keys });
  const overdue = isOverdue(p, todayString());
  // LAUN-381: the Issues and Documents tabs; `?tab=documents` in the address.
  const tab = sp.get('tab') === 'documents' ? 'documents' : 'issues';
  const pickTab = (t: 'issues' | 'documents') =>
    setSp(
      (prev) => {
        const n = new URLSearchParams(prev);
        if (t === 'documents') n.set('tab', 'documents');
        else n.delete('tab');
        return n;
      },
      { replace: true },
    );

  return (
    <div className={issueStyles.page}>
      <div className={styles.pHead}>
        <nav aria-label="Breadcrumb" className={styles.crumb}>
          <Link to={`/${org}/projects`}>Projects</Link>
        </nav>
        <div className={styles.titleRow}>
          <Logo name={p.name} src={p.avatarUrl} emoji={p.emoji} size={28} decorative />
          <h1 className={`${issueStyles.h1} ${styles.pTitle}`}>{p.name}</h1>
          <FavoriteStar kind="project" targetId={p.id} name={p.name} />
          <ProjectStatusBadge status={p.status} className={styles.state} />
          <span className={styles.spacer} />
          <ProjectFollowButton projectId={p.id} />
          <RemindMe type="project" id={p.id} className={`${ui.btn} ${ui.ghost}`} />
          <button type="button" className={`${ui.btn} ${ui.ghost}`} onClick={() => setEditing(true)}>
            Edit project
          </button>
          {isAdmin && (
            <button type="button" className={`${ui.btn} ${ui.ghost}`} onClick={() => setSavingTemplate(true)}>
              Save as template
            </button>
          )}
          {isAdmin && (
            <button type="button" className={`${ui.btn} ${ui.ghost}`} onClick={() => setDeleting(true)}>
              Delete project
            </button>
          )}
          {open && keys.length > 0 && (
            <button type="button" className={`${ui.btn} ${ui.primary}`} onClick={create}>
              Create issue
            </button>
          )}
        </div>
        {p.description && <p className={styles.description}>{p.description}</p>}
        <dl className={styles.facts}>
          <div>
            <dt>Lead</dt>
            <dd>{p.lead ? <PersonName person={p.lead} /> : <span className={styles.muted}>No lead</span>}</dd>
          </div>
          <div>
            <dt>Start</dt>
            <dd>{p.startDate ? fmtDay(p.startDate) : <span className={styles.muted}>Not set</span>}</dd>
          </div>
          <div>
            <dt>Target</dt>
            <dd className={overdue ? styles.overdue : undefined}>
              {p.targetDate ? fmtDay(p.targetDate) : <span className={styles.muted}>Not set</span>}
              {overdue && <span className={styles.srOnly}> (overdue)</span>}
            </dd>
          </div>
          <div>
            <dt>Progress</dt>
            <dd>
              <ProjectProgress project={p} wide />
            </dd>
          </div>
        </dl>
        {p.labels.length > 0 && (
          <ul className={styles.labelRow} aria-label="Project labels">
            {p.labels.map((l) => (
              <li key={l.id}>
                <LabelPill label={l} />
              </li>
            ))}
          </ul>
        )}
        <ProjectInitiatives projectId={p.id} org={org} />
        {p.teams.length > 0 && (
          <ul className={styles.teams} aria-label="Teams in this project">
            {p.teams.map((t) => (
              <li key={t.id}>
                <Link to={`/${org}/team/${t.key}`} className={styles.team}>
                  <span className={styles.teamKey}>{t.key}</span>
                  <span>{t.name}</span>
                </Link>
              </li>
            ))}
          </ul>
        )}
        {archived && (
          <div className={styles.archived} role="status">
            This project is archived.
          </div>
        )}
      </div>
      {editing && <ProjectFormDialog project={p} onClose={() => setEditing(false)} />}
      {savingTemplate && <SaveAsTemplateDialog project={p} onClose={() => setSavingTemplate(false)} />}
      {deleting && <DeleteProjectDialog project={p} onClose={() => setDeleting(false)} />}
      <ProjectLogoField project={p} />
      <ProjectPriorityField project={p} />
      <ProjectEmojiField project={p} />
      <ProjectGraph projectId={p.id} orgSlug={org} noIssues={p.issueCounts.total === 0} />
      <ProjectDependencies project={p} />
      <MilestoneList projectId={p.id} filterId={filters.milestone} />
      <ProjectResources project={p} canEdit={!archived} />
      <ProjectMembers project={p} canEdit={!archived} />
      <CustomerRequestsBlock scope={{ kind: 'project', id: p.id }} canAdd={!archived} />
      <ProjectUpdates project={p} canPost={!archived} />
      <div role="tablist" aria-label="Project content" className={docStyles.tabs}>
        {(['issues', 'documents'] as const).map((t) => (
          <button
            key={t}
            type="button"
            role="tab"
            id={`ptab-${t}`}
            aria-selected={tab === t}
            aria-controls="ptab-panel"
            tabIndex={tab === t ? 0 : -1}
            className={`${docStyles.tab} ${tab === t ? docStyles.tabOn : ''}`}
            onClick={() => pickTab(t)}
            onKeyDown={(e) => {
              if (e.key === 'ArrowRight' || e.key === 'ArrowLeft' || e.key === 'Home' || e.key === 'End') {
                e.preventDefault();
                const next =
                  e.key === 'Home'
                    ? 'issues'
                    : e.key === 'End'
                      ? 'documents'
                      : t === 'issues'
                        ? 'documents'
                        : 'issues';
                pickTab(next);
                document.getElementById(`ptab-${next}`)?.focus();
              }
            }}
          >
            {t === 'issues' ? 'Issues' : 'Documents'}
          </button>
        ))}
      </div>
      <div role="tabpanel" id="ptab-panel" aria-labelledby={`ptab-${tab}`} className={docStyles.panel}>
        {tab === 'documents' ? (
          <div className={docStyles.inTab}>
            <DocumentList
              parent={{ kind: 'project', id: p.id }}
              parentLabel={`the project ${p.name}`}
              emptyHint="Documents attached to this project are listed here."
            />
          </div>
        ) : (
          <IssueBrowser
            filters={filters}
            onChange={remembered.setFilters}
            onResetView={remembered.customised ? remembered.resetView : undefined}
            columns={remembered.columns}
            onColumnsChange={remembered.setColumns}
            display={remembered.display}
            onDisplayChange={remembered.setDisplay}
            extra={extra}
            lockProduct
            lockProject
            scopeTeams={keys.length > 0 ? keys : undefined}
            emptyTitle="No issues in this project yet"
            emptyNone={
              open && keys.length > 0 ? (
                <button type="button" className={`${ui.btn} ${ui.primary}`} onClick={create}>
                  Create the first issue
                </button>
              ) : undefined
            }
          />
        )}
      </div>
    </div>
  );
}

/** Links to the initiatives that hold this project; nothing shows while there is none (LAUN-387). */
function ProjectInitiatives({ projectId, org }: { projectId: string; org: string }) {
  const q = useProjectInitiatives(projectId);
  if (q.isError) return <p className={styles.muted}>Could not load the initiatives.</p>;
  const items = q.data ?? [];
  if (items.length === 0) return null;
  return (
    <ul className={styles.teams} aria-label="Initiatives with this project">
      {items.map((i) => (
        <li key={i.id}>
          <Link to={`/${org}/initiatives/${i.id}`} className={styles.team}>
            <span className={styles.teamKey}>Initiative</span>
            <span>{i.name}</span>
          </Link>
        </li>
      ))}
    </ul>
  );
}
