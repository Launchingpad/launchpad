import { useEffect, useState } from 'react';
import { Link } from 'react-router-dom';
import { useDocuments, type DocumentParent } from '../../api/documents';
import { useOrgSlug } from '../../api/org';
import type { Document } from '../../api/types';
import { fullDate, relativeTime } from '../../lib/time';
import { EmptyState, ErrorState, SkeletonRows } from '../../ui/States';
import { CreateDocumentDialog } from './CreateDocumentDialog';
import ui from '../../styles/ui.module.css';
import styles from './documentsPage.module.css';

/** Where a document hangs, in words (the org list shows it; a parent's own list does not need to). */
export function parentWord(
  d: Pick<Document, 'projectId' | 'teamId' | 'issueId' | 'cycleId' | 'initiativeId'>,
): string {
  if (d.projectId) return 'Project';
  if (d.teamId) return 'Team';
  if (d.issueId) return 'Issue';
  if (d.cycleId) return 'Cycle';
  if (d.initiativeId) return 'Initiative';
  return 'Workspace';
}

/** The first line of the (cut) markdown with its marks dropped: a one-line snippet. */
export function snippet(content: string): string {
  const line = content
    .split('\n')
    .map((l) => l.replace(/^[#>*\-\s]+/, '').trim())
    .find((l) => l.length > 0);
  return (line ?? '').slice(0, 160);
}

/**
 * The documents of one parent, or of the whole org (LAUN-381). A search box, the rows (title, snippet, the
 * parent for the org list, who and when), Load more, and New document. A read-only token still sees the list;
 * the server refuses the create.
 */
export function DocumentList({
  parent,
  parentLabel,
  showParent,
  headingLevel = 2,
  heading = 'Documents',
  emptyHint,
  quietError,
}: {
  /** A failed read shows one quiet line, not an alert (the issue page already has its own). */
  quietError?: boolean;
  parent: DocumentParent;
  parentLabel?: string;
  showParent?: boolean;
  headingLevel?: 1 | 2;
  heading?: string;
  emptyHint?: string;
}) {
  const org = useOrgSlug();
  const [text, setText] = useState('');
  const [creating, setCreating] = useState(false);
  // The search waits for a pause in typing (250 ms) before it asks the server.
  const [asked, setAsked] = useState('');
  useEffect(() => {
    const t = setTimeout(() => setAsked(text), 250);
    return () => clearTimeout(t);
  }, [text]);
  const list = useDocuments(parent, asked);
  const H = headingLevel === 1 ? 'h1' : 'h2';

  let body;
  if (list.isPending) body = <SkeletonRows n={4} />;
  else if (list.isError && quietError)
    body = (
      <p className={ui.hint}>
        Could not load documents.{' '}
        <button type="button" className={`${ui.btn} ${ui.ghost}`} onClick={() => void list.refetch()}>
          Try again
        </button>
      </p>
    );
  else if (list.isError)
    body = (
      <ErrorState error={list.error} onRetry={() => void list.refetch()} title="Could not load documents" />
    );
  else {
    const items = list.data.pages.flatMap((p) => p.items);
    body =
      items.length === 0 ? (
        <EmptyState title={asked.trim() ? 'No document matches' : 'No documents yet'}>
          {!asked.trim() && emptyHint && <p>{emptyHint}</p>}
        </EmptyState>
      ) : (
        <>
          <ul className={styles.list} aria-label={heading}>
            {items.map((d) => (
              <li key={d.id} className={styles.row}>
                <div className={styles.main}>
                  <Link to={`/${org}/documents/${d.id}`} className={styles.title}>
                    {d.title}
                  </Link>
                  {snippet(d.content) && <span className={styles.snippet}>{snippet(d.content)}</span>}
                </div>
                {showParent && <span className={styles.badge}>{parentWord(d)}</span>}
                <span className={styles.when} title={fullDate(d.updatedAt)}>
                  {d.creator ? `${d.creator.name} · ` : ''}
                  {relativeTime(d.updatedAt)}
                </span>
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
    <section className={styles.section} aria-label={`${heading} section`}>
      <div className={styles.head}>
        <H className={styles.h}>{heading}</H>
        <input
          type="search"
          className={`${ui.input} ${styles.search}`}
          placeholder="Search documents"
          aria-label="Search documents"
          value={text}
          onChange={(e) => setText(e.target.value)}
        />
        <button type="button" className={`${ui.btn} ${ui.primary}`} onClick={() => setCreating(true)}>
          New document
        </button>
      </div>
      {body}
      {creating && (
        <CreateDocumentDialog parent={parent} parentLabel={parentLabel} onClose={() => setCreating(false)} />
      )}
    </section>
  );
}
