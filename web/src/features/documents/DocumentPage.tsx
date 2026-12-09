import { useCallback, useEffect, useRef, useState } from 'react';
import { useQueryClient } from '@tanstack/react-query';
import { Link, useLocation, useParams } from 'react-router-dom';
import {
  useCreateDocumentComment,
  useDocument,
  useDocumentComments,
  useDocumentSubscription,
  useSetDocumentSubscription,
  useUpdateDocument,
} from '../../api/documents';
import { ApiError, errorMessage } from '../../api/errors';
import { keys } from '../../api/keys';
import { useOrgSlug } from '../../api/org';
import { useProject, useTeams } from '../../api/queries';
import type { Document } from '../../api/types';
import { usePageTitle } from '../../lib/documentTitle';
import { Markdown } from '../../lib/markdown';
import { fullDate, relativeTime } from '../../lib/time';
import { uuid } from '../../lib/uuid';
import { Avatar } from '../../ui/Avatar';
import { useToast } from '../../ui/Toast';
import { RemindMe } from '../reminders/RemindMe';
import { EmptyState, ErrorState, SkeletonRows } from '../../ui/States';
import ui from '../../styles/ui.module.css';
import styles from './documentsPage.module.css';

/** `/:org/documents/:document` (LAUN-381): read, edit (title and content, with the version check) and comment. */
export function DocumentPage() {
  const { document = '' } = useParams();
  const q = useDocument(document);
  const missing = q.error instanceof ApiError && (q.error.status === 404 || q.error.status === 400);
  usePageTitle(missing ? 'Not found' : q.data?.title);
  if (q.isPending) return <SkeletonRows />;
  if (missing) return <EmptyState title="Document not found" />;
  if (q.isError)
    return (
      <ErrorState error={q.error} onRetry={() => void q.refetch()} title="Could not load the document" />
    );
  return <Body d={q.data} />;
}

/** The parent of the document, with a link when the page for it exists. */
function Parent({ d }: { d: Document }) {
  const org = useOrgSlug();
  const teams = useTeams();
  const project = useProject(d.projectId, !!d.projectId);
  if (d.projectId)
    return (
      <>
        Project <Link to={`/${org}/projects/${d.projectId}`}>{project.data?.name ?? 'Open the project'}</Link>
      </>
    );
  if (d.teamId) {
    const t = teams.data?.find((x) => x.id === d.teamId);
    return t ? (
      <>
        Team <Link to={`/${org}/team/${t.key}/documents`}>{t.name}</Link>
      </>
    ) : (
      <>Team</>
    );
  }
  if (d.issueId) return <>An issue</>;
  if (d.cycleId) return <>A cycle</>;
  if (d.initiativeId) return <Link to={`/${org}/initiatives/${d.initiativeId}`}>An initiative</Link>;
  return <>Workspace</>;
}

function Body({ d }: { d: Document }) {
  const org = useOrgSlug();
  const [editing, setEditing] = useState(false);
  const [title, setTitle] = useState(d.title);
  const [content, setContent] = useState(d.content);
  const [error, setError] = useState<string | null>(null);
  const [conflict, setConflict] = useState(false);
  // The version the draft was made from, taken when Edit opens. A newer d.version never replaces it by itself.
  const [baseVersion, setBaseVersion] = useState(d.version);
  const update = useUpdateDocument();
  const qc = useQueryClient();
  const sent = useRef(false);
  const toast = useToast();
  const { hash } = useLocation();
  // LAUN-383: the link of a heading is this page with the heading's anchor. Only an own-origin link is made.
  const copyHeading = useCallback(
    (slug: string) => {
      const url = `${window.location.href.split('#')[0]}#${encodeURIComponent(slug)}`;
      navigator.clipboard.writeText(url).then(
        () => toast.show('Link to the heading copied'),
        () => toast.show('Could not copy the link', { kind: 'error' }),
      );
    },
    [toast],
  );
  // A link with an anchor scrolls to its heading once the text is on screen.
  useEffect(() => {
    if (editing || !hash) return;
    let id = hash.slice(1);
    try {
      id = decodeURIComponent(id);
    } catch {
      return;
    }
    window.document.getElementById(id)?.scrollIntoView();
  }, [hash, d.id, d.content, editing]);
  const archived = d.archivedAt !== null;

  const start = () => {
    setTitle(d.title);
    setContent(d.content);
    setError(null);
    setConflict(false);
    setBaseVersion(d.version);
    setEditing(true);
  };
  const save = (e: React.FormEvent) => {
    e.preventDefault();
    send(baseVersion);
  };
  const send = (version: number) => {
    if (sent.current || !title.trim()) return;
    sent.current = true;
    setError(null);
    update.mutate(
      { id: d.id, version, title: title.trim(), content },
      {
        onSuccess: () => {
          setEditing(false);
          setConflict(false);
        },
        onError: (err) => {
          if (err instanceof ApiError && err.status === 409 && err.code === 'version_conflict') {
            setConflict(true);
            void qc.invalidateQueries({ queryKey: keys.documentsAll(org) });
          } else setError(errorMessage(err));
        },
        onSettled: () => {
          sent.current = false;
        },
      },
    );
  };

  return (
    <div className={styles.page}>
      <nav aria-label="Breadcrumb" className={styles.crumb}>
        <Link to={`/${org}/documents`}>Documents</Link>
      </nav>
      {editing ? (
        <form onSubmit={save} className={styles.form} aria-label="Edit document">
          <div className={ui.field}>
            <label htmlFor="doc-edit-title">Title</label>
            <input
              id="doc-edit-title"
              className={ui.input}
              value={title}
              maxLength={255}
              required
              onChange={(e) => setTitle(e.target.value)}
            />
          </div>
          <div className={ui.field}>
            <label htmlFor="doc-edit-content">Content (markdown)</label>
            <textarea
              id="doc-edit-content"
              className={`${ui.textarea} ${styles.editor}`}
              rows={16}
              maxLength={200000}
              value={content}
              onChange={(e) => setContent(e.target.value)}
            />
          </div>
          {!conflict && d.version !== baseVersion && (
            <p role="status" className={ui.hint}>
              Someone saved a newer version while you edit. If you save, the server will refuse it and you can
              choose what to do.
            </p>
          )}
          {conflict && (
            <div role="alert" className={`${ui.banner} ${ui.errorBanner}`}>
              <span>Someone else changed this document while you edited it. Your text is still here.</span>
              <button
                type="button"
                className={ui.btn}
                onClick={() => {
                  // An explicit overwrite: the latest version, the draft kept.
                  setBaseVersion(d.version);
                  setConflict(false);
                  send(d.version);
                }}
              >
                Save over the latest
              </button>
              <button
                type="button"
                className={ui.btn}
                onClick={() => {
                  setConflict(false);
                  setEditing(false);
                }}
              >
                Discard my edit and show the latest
              </button>
            </div>
          )}
          {error && (
            <p role="alert" className={`${ui.banner} ${ui.errorBanner}`}>
              {error}
            </p>
          )}
          <div className={styles.footer}>
            <button type="button" className={`${ui.btn} ${ui.ghost}`} onClick={() => setEditing(false)}>
              Cancel
            </button>
            <button
              type="submit"
              className={`${ui.btn} ${ui.primary}`}
              disabled={update.isPending || !title.trim() || conflict}
            >
              {update.isPending ? 'Saving…' : 'Save'}
            </button>
          </div>
        </form>
      ) : (
        <>
          <div className={styles.titleRow}>
            <h1 className={styles.docTitle}>{d.title}</h1>
            <div className={styles.titleActions}>
              <SubscribeBell documentId={d.id} />
              <RemindMe type="document" id={d.id} className={`${ui.btn} ${ui.ghost}`} />
              <button type="button" className={`${ui.btn} ${ui.ghost}`} onClick={start}>
                Edit document
              </button>
            </div>
          </div>
          <p className={styles.meta}>
            <Parent d={d} /> · {d.creator ? `${d.creator.name}, ` : ''}
            <time dateTime={d.updatedAt} title={fullDate(d.updatedAt)}>
              updated {relativeTime(d.updatedAt)}
            </time>
            {archived && <span className={styles.badge}>Archived</span>}
          </p>
          <div className={styles.content}>
            {d.content.trim() ? (
              <Markdown text={d.content} onCopyHeading={copyHeading} />
            ) : (
              <p className={ui.hint}>This document is empty.</p>
            )}
          </div>
        </>
      )}
      <DocumentComments documentId={d.id} />
    </div>
  );
}

/** The subscribe bell (LAUN-395). Hidden while loading and when the server refuses the read (an agent token). */
function SubscribeBell({ documentId }: { documentId: string }) {
  const q = useDocumentSubscription(documentId);
  const set = useSetDocumentSubscription(documentId);
  if (!q.data) return null;
  const on = q.data.subscribed;
  return (
    <>
      {set.isError && (
        <span className={ui.hint} role="alert">
          Could not save. Try again.
        </span>
      )}
      <button
        type="button"
        className={`${ui.btn} ${ui.ghost}`}
        title={
          on
            ? 'You get an inbox item for edits and new comments.'
            : 'Get an inbox item for edits and new comments.'
        }
        // aria-disabled, not disabled: a disabled button drops keyboard focus while the write runs.
        aria-disabled={set.isPending || undefined}
        onClick={() => {
          if (!set.isPending) set.mutate(!on);
        }}
      >
        {on ? 'Unsubscribe' : 'Subscribe'}
      </button>
    </>
  );
}

function DocumentComments({ documentId }: { documentId: string }) {
  const q = useDocumentComments(documentId);
  const post = useCreateDocumentComment(documentId);
  const [text, setText] = useState('');
  const [error, setError] = useState<string | null>(null);
  const attempt = useRef<{ key: string; draft: string } | null>(null);
  const sent = useRef(false);

  const submit = (e: React.FormEvent) => {
    e.preventDefault();
    const body = text.trim();
    if (!body || sent.current) return;
    if (!attempt.current || attempt.current.draft !== body) attempt.current = { key: uuid(), draft: body };
    sent.current = true;
    setError(null);
    post.mutate(
      { body, key: attempt.current.key },
      {
        onSuccess: () => {
          attempt.current = null;
          setText('');
        },
        onError: (err) => setError(errorMessage(err)),
        onSettled: () => {
          sent.current = false;
        },
      },
    );
  };

  return (
    <section aria-labelledby="doc-comments-h" className={styles.comments}>
      <h2 id="doc-comments-h" className={styles.h}>
        Comments
      </h2>
      {q.isPending ? (
        <SkeletonRows n={2} />
      ) : q.isError ? (
        <ErrorState error={q.error} onRetry={() => void q.refetch()} title="Could not load comments" />
      ) : q.data.length === 0 ? (
        <p className={ui.hint}>No comments yet.</p>
      ) : (
        <ul className={styles.commentList}>
          {q.data.map((c) => (
            <li key={c.id} className={styles.comment}>
              <div className={styles.commentHead}>
                <Avatar name={c.author?.name ?? '?'} username={c.author?.username} />
                <strong>{c.author?.name ?? 'Deleted user'}</strong>
                <time dateTime={c.createdAt} title={fullDate(c.createdAt)} className={ui.hint}>
                  {relativeTime(c.createdAt)}
                </time>
              </div>
              <Markdown text={c.body} />
            </li>
          ))}
        </ul>
      )}
      <form onSubmit={submit} className={styles.form} aria-label="Add a comment">
        <label className="sr-only" htmlFor="doc-comment">
          Write a comment
        </label>
        <textarea
          id="doc-comment"
          className={ui.textarea}
          rows={3}
          maxLength={100000}
          placeholder="Write a comment"
          value={text}
          onChange={(e) => setText(e.target.value)}
        />
        {error && (
          <p role="alert" className={`${ui.banner} ${ui.errorBanner}`}>
            {error}
          </p>
        )}
        <div className={styles.footer}>
          <button
            type="submit"
            className={`${ui.btn} ${ui.primary}`}
            disabled={post.isPending || !text.trim()}
          >
            {post.isPending ? 'Sending…' : 'Comment'}
          </button>
        </div>
      </form>
    </section>
  );
}
