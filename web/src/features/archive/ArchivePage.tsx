import { useState } from 'react';
import { Link, useParams } from 'react-router-dom';
import { ApiError } from '../../api/errors';
import { useOrgSlug } from '../../api/org';
import { useArchivedIssues, useSetIssueArchived, useTeams } from '../../api/queries';
import { usePageTitle } from '../../lib/documentTitle';
import { fullDate, relativeTime, useDisplayFormats } from '../../lib/time';
import { StatusIcon } from '../../ui/Icons';
import { EmptyState, ErrorState, SkeletonRows } from '../../ui/States';
import ui from '../../styles/ui.module.css';
import styles from './archive.module.css';

/**
 * The archive of one team (LAUN-257, decisions-T80 #11): the archived issues, newest archive first, a title
 * search and a Restore button on each row. Read access sees the list; restoring needs write access (the
 * server refuses a read token). A team that hides from the caller is "not found", as everywhere (T20).
 */
export function ArchivePage() {
  useDisplayFormats(); // LAUN-354: draw again when the date formats change
  const org = useOrgSlug();
  const { team = '' } = useParams();
  const teams = useTeams();
  const teamRow = teams.data?.find((t) => t.key.toLowerCase() === team.toLowerCase());
  const [text, setText] = useState('');
  const list = useArchivedIssues(teamRow?.key, text);
  const restore = useSetIssueArchived();
  const [error, setError] = useState<string | null>(null);
  usePageTitle('Archive');

  let body;
  if (teams.isPending) body = <SkeletonRows />;
  else if (teams.isError)
    body = (
      <ErrorState error={teams.error} onRetry={() => void teams.refetch()} title="Could not load teams" />
    );
  else if (!teamRow) body = <EmptyState title="Team not found" />;
  else if (list.isPending) body = <SkeletonRows />;
  else if (list.isError)
    body = (
      <ErrorState error={list.error} onRetry={() => void list.refetch()} title="Could not load the archive" />
    );
  else {
    const items = list.data.pages.flatMap((p) => p.items);
    body =
      items.length === 0 ? (
        <EmptyState title={text.trim() ? 'No archived issue matches' : 'The archive is empty'}>
          {!text.trim() && (
            <p>
              An admin can archive closed issues by itself in Settings, Teams, Automations. You can also
              archive a completed or canceled issue by hand, with Archive issue on its page.
            </p>
          )}
        </EmptyState>
      ) : (
        <>
          <ul className={styles.list} aria-label="Archived issues">
            {items.map((i) => (
              <li key={i.id} className={styles.row}>
                <Link to={`/${org}/issue/${i.identifier}`} className={styles.title}>
                  <StatusIcon type={i.state.type} color={i.state.color} name={i.state.name} />
                  <span className={styles.id}>{i.identifier}</span>
                  {i.title}
                </Link>
                <span className={styles.when} title={fullDate(i.archivedAt)}>
                  {relativeTime(i.archivedAt)}
                </span>
                <button
                  type="button"
                  className={`${ui.btn} ${ui.ghost}`}
                  aria-label={`Restore ${i.identifier}`}
                  disabled={restore.isPending}
                  onClick={() => {
                    setError(null);
                    restore.mutate(
                      { issue: i.identifier, archive: false },
                      {
                        onError: (e) =>
                          setError(
                            e instanceof ApiError && e.status === 403
                              ? 'Write access is needed to restore an issue.'
                              : `Could not restore ${i.identifier}. Try again.`,
                          ),
                      },
                    );
                  }}
                >
                  Restore
                </button>
              </li>
            ))}
          </ul>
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
        </>
      );
  }

  return (
    <div className={styles.page}>
      <div className={styles.head}>
        <h1 className={styles.h1}>{teamRow ? `${teamRow.key} archive` : 'Archive'}</h1>
        <input
          type="search"
          className={`${ui.input} ${styles.search}`}
          placeholder="Search archived titles"
          aria-label="Search archived issues"
          value={text}
          onChange={(e) => setText(e.target.value)}
        />
      </div>
      {error && (
        <p role="alert" className={`${ui.banner} ${ui.errorBanner}`}>
          {error}
        </p>
      )}
      <div className={styles.scroll}>{body}</div>
    </div>
  );
}
