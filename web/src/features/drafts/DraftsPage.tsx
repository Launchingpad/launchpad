import { Link } from 'react-router-dom';
import { useOrgSlug } from '../../api/org';
import { useCommentDraftApi, useCommentDrafts, useIssueDraftApi, useIssueDrafts } from '../../api/queries';
import type { CommentDraft, IssueDraft } from '../../api/types';
import { commentDraftKey, issueDraftKey, readDraft, removeDraft, type SyncedDraft } from '../../lib/drafts';
import { usePageTitle } from '../../lib/documentTitle';
import { relativeTime } from '../../lib/time';
import { IconDraft } from '../../ui/Icons';
import { EmptyState, ErrorState, SkeletonRows } from '../../ui/States';
import { useToast } from '../../ui/Toast';
import { useAuthedSession } from '../auth/session';
import { useUi } from '../shell/ui-context';
import ui from '../../styles/ui.module.css';
import styles from '../reviews/reviews.module.css';

/** The first line of the description, cut short, as plain text. */
const snippet = (d: IssueDraft) => (d.description.trim().split('\n')[0] ?? '').slice(0, 140);

function Row({ d }: { d: IssueDraft }) {
  const { openCreate } = useUi();
  const api = useIssueDraftApi();
  const toast = useToast();
  const org = useOrgSlug();
  const userId = useAuthedSession().user.id;
  const title = d.title.trim() || 'Untitled draft';
  const text = snippet(d);
  return (
    <li className={styles.row}>
      <span className={styles.icon} aria-hidden="true">
        <IconDraft />
      </span>
      <div className={styles.body}>
        {/* The draft is the person's own text: a plain text node, never HTML or Markdown. */}
        <span className={styles.title}>{title}</span>
        <div className={styles.meta}>
          {d.team && <span className={styles.chip}>{d.team}</span>}
          {text && <span className={styles.text}>{text}</span>}
        </div>
      </div>
      <time className={styles.when} dateTime={d.updatedAt} title={d.updatedAt}>
        {relativeTime(d.updatedAt)}
      </time>
      <button
        type="button"
        className={`${ui.btn} ${ui.primary}`}
        aria-label={`Open draft: ${title}`}
        onClick={() => openCreate({ draft: d })}
      >
        Open
      </button>
      <button
        type="button"
        className={ui.btn}
        aria-label={`Discard draft: ${title}`}
        onClick={(e) => {
          // After the row is gone, focus moves to the next row (or the one before, or the heading).
          const li = e.currentTarget.closest('li');
          const near = li?.nextElementSibling ?? li?.previousElementSibling ?? null;
          void api.remove(d.id).then(
            () => {
              // The same draft kept in this browser must not come back at the next open (decisions-T62 #8).
              const key = issueDraftKey(userId, org);
              if (readDraft<SyncedDraft>(key)?.id === d.id) removeDraft(key);
              toast.show('Draft discarded');
              const target = near?.isConnected ? near.querySelector('button') : null;
              (target ?? document.getElementById('drafts-h'))?.focus();
            },
            () => toast.show('Could not discard the draft. Try again.', { kind: 'error' }),
          );
        }}
      >
        Discard
      </button>
    </li>
  );
}

/** LAUN-351: a saved unsent comment. Open goes to the issue, where the box holds the text. */
function CommentRow({ d }: { d: CommentDraft }) {
  const api = useCommentDraftApi();
  const toast = useToast();
  const org = useOrgSlug();
  const userId = useAuthedSession().user.id;
  const title = `Comment on ${d.issue}`;
  const text = (d.body.trim().split('\n')[0] ?? '').slice(0, 140);
  return (
    <li className={styles.row}>
      <span className={styles.icon} aria-hidden="true">
        <IconDraft />
      </span>
      <div className={styles.body}>
        {/* Plain text nodes: the comment is the person's own text, never HTML or Markdown. */}
        <span className={styles.title}>{title}</span>
        <div className={styles.meta}>
          <span className={styles.chip}>{d.issueTitle}</span>
          {text && <span className={styles.text}>{text}</span>}
        </div>
      </div>
      <time className={styles.when} dateTime={d.updatedAt} title={d.updatedAt}>
        {relativeTime(d.updatedAt)}
      </time>
      <Link
        className={`${ui.btn} ${ui.primary}`}
        to={`/${org}/issue/${d.issue}`}
        aria-label={`Open draft: ${title}`}
      >
        Open
      </Link>
      <button
        type="button"
        className={ui.btn}
        aria-label={`Discard draft: ${title}`}
        onClick={(e) => {
          const li = e.currentTarget.closest('li');
          const near = li?.nextElementSibling ?? li?.previousElementSibling ?? null;
          void api.remove(d.issue).then(
            () => {
              // The copy in this browser must not bring it back at the next open of the issue.
              removeDraft(commentDraftKey(userId, org, d.issue));
              toast.show('Draft discarded');
              const target = near?.isConnected ? near.querySelector('button, a') : null;
              ((target as HTMLElement | null) ?? document.getElementById('drafts-h'))?.focus();
            },
            () => toast.show('Could not discard the draft. Try again.', { kind: 'error' }),
          );
        }}
      >
        Discard
      </button>
    </li>
  );
}

type Item = { kind: 'issue'; d: IssueDraft } | { kind: 'comment'; d: CommentDraft };

/** `/:org/drafts` (LAUN-266, LAUN-351): the person's saved new-issue and comment drafts, newest first. */
export function DraftsPage() {
  usePageTitle('Drafts');
  const q = useIssueDrafts();
  const cq = useCommentDrafts();
  // Both kinds in one list. A comment list that fails does not hide the issue drafts, and the other way round.
  const items: Item[] = [
    ...(q.data ?? []).map((d): Item => ({ kind: 'issue', d })),
    ...(cq.data ?? []).map((d): Item => ({ kind: 'comment', d })),
  ].sort((a, b) => Date.parse(b.d.updatedAt) - Date.parse(a.d.updatedAt));
  const pending = q.isPending || cq.isPending;
  const failed = q.isError ? q : cq.isError ? cq : undefined;
  return (
    <section className={styles.page} aria-labelledby="drafts-h">
      <header className={styles.head}>
        <h1 id="drafts-h" tabIndex={-1} className={styles.h1}>
          Drafts
        </h1>
      </header>
      {pending && items.length === 0 ? (
        <SkeletonRows />
      ) : failed && items.length === 0 ? (
        <ErrorState error={failed.error} onRetry={() => void failed.refetch()} />
      ) : items.length === 0 ? (
        <EmptyState title="No drafts">
          A new issue or a comment you do not send is kept here for 6 months, on every device.
        </EmptyState>
      ) : (
        <>
          {failed && (
            <p role="status" className={ui.banner}>
              Some drafts could not be loaded.{' '}
              <button type="button" className={ui.btn} onClick={() => void failed.refetch()}>
                Retry
              </button>
            </p>
          )}
          <ul className={styles.list}>
            {items.map((it) =>
              it.kind === 'issue' ? (
                <Row key={`i-${it.d.id}`} d={it.d} />
              ) : (
                <CommentRow key={`c-${it.d.issueId}`} d={it.d} />
              ),
            )}
          </ul>
        </>
      )}
    </section>
  );
}
