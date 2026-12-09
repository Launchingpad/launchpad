import { useState } from 'react';
import { Link, useParams, useSearchParams } from 'react-router-dom';
import { ApiError } from '../../api/errors';
import { useOrgSlug } from '../../api/org';
import { useTeams } from '../../api/queries';
import {
  useCreateRelease,
  useLinkReleaseIssues,
  useRelease,
  useReleasePipeline,
  useReleases,
  useUnlinkReleaseIssue,
  useUpdateRelease,
  type Release,
  type ReleaseStage,
} from '../../api/releases';
import { usePageTitle } from '../../lib/documentTitle';
import { EmptyState, ErrorState, SkeletonRows } from '../../ui/States';
import ui from '../../styles/ui.module.css';
import styles from './releases.module.css';

function writeError(e: unknown, what: string): string {
  if (e instanceof ApiError && e.status === 403) return 'Write access is needed to change releases.';
  if (e instanceof ApiError && e.status === 409) return `${what}: that version already exists.`;
  if (e instanceof ApiError && e.status === 400) return `${what}: ${e.message}`;
  return `${what}. Try again.`;
}

/**
 * The releases of one team (LAUN-398, decisions-T137): a board with one column per pipeline stage, a form for a
 * new release, and a panel for the open release (`?release=`): its stage, its linked issues, its notes. The pipeline
 * itself is edited through the API (an admin route). A team that hides from the caller is "not found" (T20).
 */
export function ReleasesPage() {
  const org = useOrgSlug();
  const { team = '' } = useParams();
  const teams = useTeams();
  const teamRow = teams.data?.find((t) => t.key.toLowerCase() === team.toLowerCase());
  const key = teamRow?.key;
  const pipeline = useReleasePipeline(key);
  const list = useReleases(key);
  const [params, setParams] = useSearchParams();
  const open = params.get('release') ?? undefined;
  usePageTitle('Releases');

  let body;
  if (teams.isPending) body = <SkeletonRows />;
  else if (teams.isError)
    body = (
      <ErrorState error={teams.error} onRetry={() => void teams.refetch()} title="Could not load teams" />
    );
  else if (!teamRow) body = <EmptyState title="Team not found" />;
  else if (pipeline.isPending || list.isPending) body = <SkeletonRows />;
  else if (pipeline.isError)
    body = (
      <ErrorState
        error={pipeline.error}
        onRetry={() => void pipeline.refetch()}
        title="Could not load the pipeline"
      />
    );
  else if (list.isError)
    body = (
      <ErrorState error={list.error} onRetry={() => void list.refetch()} title="Could not load releases" />
    );
  else if (pipeline.data.stages.length === 0)
    body = (
      <EmptyState title="No release pipeline">
        <p>
          An admin sets the stages of the pipeline through the API (PUT release-pipeline). Releases need a
          stage.
        </p>
      </EmptyState>
    );
  else {
    const stages = pipeline.data.stages;
    const releases = list.data.pages.flatMap((p) => p.items);
    body = (
      <>
        <NewRelease team={teamRow!.key} stages={stages} onCreated={(id) => setParams({ release: id })} />
        {releases.length === 0 && <EmptyState title="No releases yet" />}
        <div className={styles.board} role="list" aria-label="Release stages">
          {stages.map((st) => {
            const here = releases.filter((r) => r.stageId === st.id);
            return (
              <section key={st.id} className={styles.col} role="listitem" aria-label={`Stage ${st.name}`}>
                <h2 className={styles.stage}>
                  {st.name} <span className={styles.count}>{here.length}</span>
                </h2>
                <ul className={styles.cards}>
                  {here.map((r) => (
                    <ReleaseCard
                      key={r.id}
                      release={r}
                      active={open === r.id}
                      onOpen={() => setParams({ release: r.id })}
                    />
                  ))}
                </ul>
              </section>
            );
          })}
        </div>
        {list.hasNextPage && (
          <div className={styles.more}>
            <button
              type="button"
              className={`${ui.btn} ${ui.ghost}`}
              disabled={list.isFetchingNextPage}
              onClick={() => void list.fetchNextPage()}
            >
              Load more
            </button>
          </div>
        )}
        {open && (
          <ReleasePanel
            team={teamRow!.key}
            org={org}
            id={open}
            stages={stages}
            onClose={() => setParams({})}
          />
        )}
      </>
    );
  }

  return (
    <div className={styles.page}>
      <div className={styles.head}>
        <h1 className={styles.h1}>{key ? `${key} releases` : 'Releases'}</h1>
      </div>
      <div className={styles.scroll}>{body}</div>
    </div>
  );
}

function ReleaseCard({ release, active, onOpen }: { release: Release; active: boolean; onOpen: () => void }) {
  return (
    <li>
      <button
        type="button"
        className={`${styles.card} ${active ? styles.activeCard : ''}`}
        aria-pressed={active}
        aria-label={`Open release ${release.version}`}
        onClick={onOpen}
      >
        <span className={styles.name}>{release.name}</span>
        <span className={styles.version}>{release.version}</span>
        <span className={styles.meta}>
          {release.issueCount} {release.issueCount === 1 ? 'issue' : 'issues'}
        </span>
      </button>
    </li>
  );
}

function NewRelease({
  team,
  stages,
  onCreated,
}: {
  team: string;
  stages: ReleaseStage[];
  onCreated: (id: string) => void;
}) {
  const create = useCreateRelease(team);
  const [name, setName] = useState('');
  const [version, setVersion] = useState('');
  const [stageId, setStageId] = useState('');
  const [error, setError] = useState<string | null>(null);
  return (
    <form
      className={styles.form}
      aria-label="New release"
      onSubmit={(e) => {
        e.preventDefault();
        setError(null);
        create.mutate(
          { name: name.trim(), version: version.trim(), ...(stageId ? { stageId } : {}) },
          {
            onSuccess: (r) => {
              setName('');
              setVersion('');
              onCreated(r.id);
            },
            onError: (err) => setError(writeError(err, 'Could not create the release')),
          },
        );
      }}
    >
      <input
        className={ui.input}
        placeholder="Name"
        aria-label="Release name"
        value={name}
        maxLength={100}
        onChange={(e) => setName(e.target.value)}
      />
      <input
        className={ui.input}
        placeholder="Version"
        aria-label="Release version"
        value={version}
        maxLength={64}
        onChange={(e) => setVersion(e.target.value)}
      />
      <select
        className={ui.input}
        aria-label="First stage"
        value={stageId}
        onChange={(e) => setStageId(e.target.value)}
      >
        <option value="">First stage</option>
        {stages.map((s) => (
          <option key={s.id} value={s.id}>
            {s.name}
          </option>
        ))}
      </select>
      <button
        type="submit"
        className={`${ui.btn} ${ui.primary}`}
        disabled={create.isPending || !name.trim() || !version.trim()}
      >
        New release
      </button>
      {error && (
        <p role="alert" className={`${ui.banner} ${ui.errorBanner}`}>
          {error}
        </p>
      )}
    </form>
  );
}

function ReleasePanel({
  team,
  org,
  id,
  stages,
  onClose,
}: {
  team: string;
  org: string;
  id: string;
  stages: ReleaseStage[];
  onClose: () => void;
}) {
  const rel = useRelease(team, id);
  const update = useUpdateRelease(team);
  const link = useLinkReleaseIssues(team);
  const unlink = useUnlinkReleaseIssue(team);
  const [refs, setRefs] = useState('');
  const [error, setError] = useState<string | null>(null);

  if (rel.isPending) return <SkeletonRows />;
  if (rel.isError)
    return (
      <ErrorState error={rel.error} onRetry={() => void rel.refetch()} title="Could not load the release" />
    );
  const r = rel.data;
  return (
    <aside className={styles.panel} aria-label={`Release ${r.version}`}>
      <div className={styles.panelHead}>
        <h2 className={styles.panelTitle}>
          {r.name} <span className={styles.version}>{r.version}</span>
        </h2>
        <button type="button" className={`${ui.btn} ${ui.ghost}`} onClick={onClose}>
          Close
        </button>
      </div>
      {error && (
        <p role="alert" className={`${ui.banner} ${ui.errorBanner}`}>
          {error}
        </p>
      )}
      <label className={styles.field}>
        Stage
        <select
          className={ui.input}
          aria-label="Stage"
          value={r.stageId}
          disabled={update.isPending}
          onChange={(e) => {
            setError(null);
            update.mutate(
              { id: r.id, stageId: e.target.value },
              { onError: (err) => setError(writeError(err, 'Could not change the stage')) },
            );
          }}
        >
          {stages.map((s) => (
            <option key={s.id} value={s.id}>
              {s.name}
            </option>
          ))}
        </select>
      </label>
      {stages.find((s) => s.id === r.stageId)?.targetStateId && (
        <p className={styles.hint}>
          Entering a stage with a target state moves the linked issues forward only.
        </p>
      )}
      <h3 className={styles.h3}>Issues</h3>
      {r.issues.length === 0 ? (
        <p className={styles.hint}>No issue is linked.</p>
      ) : (
        <ul className={styles.issues} aria-label="Linked issues">
          {r.issues.map((i) => (
            <li key={i.id} className={styles.issue}>
              <Link to={`/${org}/issue/${i.identifier}`}>
                <span className={styles.id}>{i.identifier}</span> {i.title}
              </Link>
              <span className={styles.meta}>{i.stateName}</span>
              <button
                type="button"
                className={`${ui.btn} ${ui.ghost}`}
                aria-label={`Unlink ${i.identifier}`}
                disabled={unlink.isPending}
                onClick={() => {
                  setError(null);
                  unlink.mutate(
                    { id: r.id, issue: i.identifier },
                    { onError: (err) => setError(writeError(err, `Could not unlink ${i.identifier}`)) },
                  );
                }}
              >
                Unlink
              </button>
            </li>
          ))}
        </ul>
      )}
      <form
        className={styles.linkForm}
        aria-label="Link issues"
        onSubmit={(e) => {
          e.preventDefault();
          const issues = refs
            .split(/[\s,]+/)
            .map((s) => s.trim().toUpperCase())
            .filter(Boolean);
          if (issues.length === 0) return;
          setError(null);
          link.mutate(
            { id: r.id, issues },
            {
              onSuccess: () => setRefs(''),
              onError: (err) => setError(writeError(err, 'Could not link the issues')),
            },
          );
        }}
      >
        <input
          className={ui.input}
          placeholder={`Issues of ${team}, like ${team}-12`}
          aria-label="Issue identifiers"
          value={refs}
          onChange={(e) => setRefs(e.target.value)}
        />
        <button type="submit" className={`${ui.btn} ${ui.ghost}`} disabled={link.isPending || !refs.trim()}>
          Link issues
        </button>
      </form>
      <h3 className={styles.h3}>Release notes</h3>
      {/* Markdown, shown as plain text: titles are never parsed as HTML (decisions-T119 #12). */}
      <pre className={styles.notes} aria-label="Release notes">
        {r.notes}
      </pre>
    </aside>
  );
}
