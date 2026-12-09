import { useEffect, useRef, useState, type ReactNode } from 'react';
import { PersonAvatar, PersonName } from '../../ui/PersonName';
import { useQueryClient } from '@tanstack/react-query';
import { keys } from '../../api/keys';
import { useOrgSlug } from '../../api/org';
import { useNavigate } from 'react-router-dom';
import { isSubmitKey, personName } from '../../lib/prefs';
import { useEmoticons } from '../../lib/emoticons';
import {
  useMyPrefs,
  useCreateComment,
  useDeleteComment,
  useEditComment,
  useIssueFromComment,
} from '../../api/queries';
import { useResolveThread } from '../../api/documentVersions';
import { ApiError, errorMessage } from '../../api/errors';
import type { Comment } from '../../api/types';
import { relativeTime, fullDate, useDisplayFormats } from '../../lib/time';
import { uuid } from '../../lib/uuid';
import {
  commentDraftKey,
  pendingCommentDeleteKey,
  readDraft,
  removeDraft,
  writeDraft,
} from '../../lib/drafts';
import { useCommentDraftSync } from './useCommentDraft';
import { Markdown } from '../../lib/markdown';
import { Avatar } from '../../ui/Avatar';
import { Menu } from '../../ui/Menu';
import { useMarkdownTools } from '../../ui/MarkdownTools';
import { ReactionBar } from '../../ui/ReactionBar';
import { useAuthedSession } from '../auth/session';
import ui from '../../styles/ui.module.css';
import styles from './issues.module.css';
import detail from './detail.module.css';

export interface Node {
  c: Comment;
  children: Node[];
}

export function buildTree(list: Comment[]): Node[] {
  const byId = new Map<string, Node>();
  for (const c of list) byId.set(c.id, { c, children: [] });
  const roots: Node[] = [];
  for (const c of list) {
    const n = byId.get(c.id)!;
    const parent = c.parentId ? byId.get(c.parentId) : undefined;
    if (parent) parent.children.push(n);
    else roots.push(n);
  }
  return roots;
}

export function Compose({
  identifier,
  parentId,
  onDone,
  autoFocus,
  label,
}: {
  identifier: string;
  parentId?: string;
  onDone?: () => void;
  autoFocus?: boolean;
  label: string;
}) {
  const create = useCreateComment(identifier);
  // LAUN-266: an unsent top-level comment is kept in this browser per person, org and issue (lib/drafts.ts).
  // A reply or an edit is short and keeps nothing.
  const org = useOrgSlug();
  const userId = useAuthedSession().user.id;
  const draftKey = parentId || !userId ? undefined : commentDraftKey(userId, org, identifier);
  const { submitKey, convertEmoticons } = useMyPrefs(); // LAUN-297: Enter or Cmd/Ctrl+Enter sends; LAUN-354: emoticons
  const [text, setText] = useState(() => readDraft<string>(draftKey) ?? '');
  const setBody = (v: string) => {
    if (failed.current) {
      key.current = uuid();
      failed.current = false;
    }
    setText(v);
  };
  const emo = useEmoticons(convertEmoticons, setBody);
  const composeRef = useRef<HTMLTextAreaElement>(null);
  // LAUN-290: the toolbar and the slash menu write through the same setter, so a retry key and the draft see them.
  const md = useMarkdownTools({
    value: text,
    setValue: setBody,
    inputRef: composeRef,
    isSubmit: (e) => isSubmitKey(e.nativeEvent, submitKey),
  });
  const [error, setError] = useState<string | null>(null);
  // LAUN-351: the server copy (decisions-T113), so the comment follows the person to another device.
  const draftSync = useCommentDraftSync(
    identifier,
    draftKey,
    userId ? pendingCommentDeleteKey(userId, org) : undefined,
    text,
    setText,
  );
  // Also covers text that a file drop appends.
  useEffect(() => {
    if (!draftKey) return;
    if (text.trim()) writeDraft(draftKey, text);
    else removeDraft(draftKey);
  }, [draftKey, text]);
  const key = useRef(uuid());
  const failed = useRef(false);
  async function submit() {
    if (!text.trim()) return;
    setError(null);
    try {
      await create.mutateAsync({ body: text.trim(), parentId, idempotencyKey: key.current });
      key.current = uuid();
      failed.current = false;
      setText('');
      removeDraft(draftKey);
      draftSync.sent();
      onDone?.();
    } catch (e) {
      failed.current = true; // a retry of the SAME text may reuse the key; changed text may not
      setError(errorMessage(e));
    }
  }
  return (
    <form
      className={`${styles.compose} ${detail.inputCard}`}
      onSubmit={(e) => {
        e.preventDefault();
        void submit();
      }}
    >
      <label className="sr-only" htmlFor={`compose-${parentId ?? 'root'}`}>
        {label}
      </label>
      {md.toolbar}
      <textarea
        id={`compose-${parentId ?? 'root'}`}
        ref={composeRef}
        className={ui.textarea}
        placeholder={label}
        value={text}
        autoFocus={autoFocus}
        onChange={emo.onChange}
        onSelect={md.onSelect}
        {...md.inputProps}
        onKeyDown={(e) => {
          if (md.onKeyDown(e)) return;
          if (emo.onKeyDown(e)) return;
          if (isSubmitKey(e.nativeEvent, submitKey)) {
            e.preventDefault();
            void submit();
          }
        }}
      />
      {md.menu}
      {error && (
        <p role="alert" className={`${ui.banner} ${ui.errorBanner}`}>
          {error}
        </p>
      )}
      <div className={styles.composeBtns}>
        {onDone && (
          <button type="button" className={ui.btn} onClick={onDone}>
            Cancel
          </button>
        )}
        <button
          type="submit"
          className={`${ui.btn} ${ui.primary}`}
          disabled={create.isPending || !text.trim()}
        >
          {create.isPending ? 'Sending…' : parentId ? 'Reply' : 'Comment'}
        </button>
      </div>
    </form>
  );
}

/**
 * A top-level comment is a card in the Activity timeline (LAUN-48): a gutter cell for the line, then the
 * card. A reply keeps the plain nested item.
 */
function ItemShell({ card, id, children }: { card?: boolean; id: string; children: ReactNode }) {
  // tabIndex -1: a deep link moves focus here (it is not in the tab order).
  // The id is the anchor of "Copy link" (#comment-<id>); :target marks it (LAUN-261).
  if (!card)
    return (
      <li id={`comment-${id}`} tabIndex={-1} className={styles.comment}>
        {children}
      </li>
    );
  return (
    <li id={`comment-${id}`} tabIndex={-1} className={detail.commentItem}>
      <span className={detail.gutter} aria-hidden="true" />
      <div className={detail.card}>{children}</div>
    </li>
  );
}

export function CommentItem({
  node,
  identifier,
  agents,
  card,
}: {
  node: Node;
  identifier: string;
  /** ids of agent users: their comments say so (the comment itself does not record how it was made) */
  agents?: Set<string>;
  card?: boolean;
}) {
  useDisplayFormats(); // LAUN-354: draw again when the date formats change
  const { user } = useAuthedSession();
  const { c } = node;
  const [mode, setMode] = useState<'view' | 'edit' | 'reply' | 'delete'>('view');
  const [draft, setDraft] = useState(c.body);
  const [error, setError] = useState<string | null>(null);
  const edit = useEditComment(identifier);
  const del = useDeleteComment(identifier);
  const resolve = useResolveThread(identifier, 'issue');
  const fromComment = useIssueFromComment();
  const navigate = useNavigate();
  const fromKey = useRef(uuid());
  const [shown, setShown] = useState(false); // a resolved thread is folded until shown (T60 #6)
  const [copied, setCopied] = useState(false);
  const mine = c.author?.id === user.id;
  const resolved = !!c.resolvedAt;
  const hash = `#comment-${c.id}`;
  // A thread resolved (here or elsewhere) starts folded again; a reopened one has nothing to fold.
  useEffect(() => setShown(false), [resolved]);
  // A deep link opens the folded thread, scrolls to the comment and moves focus to it. It is applied
  // once per hash: a refetch (a new node) or a later fold by the reader does not apply it again.
  const applied = useRef<string | null>(null);
  useEffect(() => {
    const h = window.location.hash;
    if (!h || applied.current === h) return;
    const self = h === hash;
    if (!self && !(card && hasReply(node, h))) return;
    applied.current = h;
    setShown(true);
    if (self) {
      const el = document.getElementById(`comment-${c.id}`);
      el?.scrollIntoView?.({ block: 'center' });
      el?.focus({ preventScroll: true });
    }
  }, [hash, c.id, card, node]);
  const replyCount = countReplies(node);
  const { nameDisplay, convertEmoticons } = useMyPrefs();
  const emoEdit = useEmoticons(convertEmoticons, setDraft);
  const editRef = useRef<HTMLTextAreaElement>(null);
  const mdEdit = useMarkdownTools({ value: draft, setValue: setDraft, inputRef: editRef });
  const authorName = personName(c.author, nameDisplay) || 'Deleted user';
  // A task-box click shows at once; kept until the refetched comment carries the same text.
  // `base` is the stored body it was made from: a different stored body (ours landed, or another
  // edit arrived) ends it, whatever the server kept. It also ends when the save settles.
  const qc = useQueryClient();
  const org = useOrgSlug();
  const [pending, setPending] = useState<{ text: string; base: string } | null>(null);
  const toggling = useRef(false);
  useEffect(() => {
    if (pending !== null && c.body !== pending.base) setPending(null);
  }, [c.body, pending]);
  const shownBody = pending?.text ?? c.body;

  async function makeIssue(asSubIssue: boolean) {
    setError(null);
    try {
      const is = await fromComment.mutateAsync({ id: c.id, asSubIssue, idempotencyKey: fromKey.current });
      fromKey.current = uuid();
      navigate(`/${org}/issue/${is.identifier}`);
    } catch (err) {
      fromKey.current = uuid();
      setError(errorMessage(err));
    }
  }
  async function copyLink() {
    const url = `${window.location.origin}/${org}/issue/${identifier}${hash}`;
    try {
      await navigator.clipboard.writeText(url);
      setCopied(true);
      window.setTimeout(() => setCopied(false), 2000);
    } catch {
      setError('Could not copy the link.');
    }
  }
  async function setResolved(next: boolean) {
    setError(null);
    try {
      await resolve.mutateAsync({ commentId: c.id, resolved: next });
    } catch (err) {
      setError(errorMessage(err));
    }
  }

  // A resolved thread folds into one line (decisions-T60 #6).
  if (card && resolved && !shown) {
    return (
      <ItemShell card id={c.id}>
        <div className={detail.resolvedLine}>
          <span>
            Resolved by {c.resolvedBy?.name ?? 'a deleted user'} · {c.author?.name ?? 'Deleted user'}'s
            thread, {replyCount === 1 ? '1 reply' : `${replyCount} replies`}
          </span>
          <button
            type="button"
            className={`${ui.btn} ${ui.ghost}`}
            aria-expanded="false"
            onClick={() => setShown(true)}
          >
            Show
          </button>
          <button
            type="button"
            className={`${ui.btn} ${ui.ghost}`}
            disabled={resolve.isPending}
            onClick={() => void setResolved(false)}
          >
            Reopen
          </button>
        </div>
        {error && (
          <p role="alert" className={`${ui.banner} ${ui.errorBanner}`}>
            {error}
          </p>
        )}
      </ItemShell>
    );
  }

  return (
    <ItemShell card={card} id={c.id}>
      <div className={styles.commentHead}>
        {c.author ? <PersonAvatar person={c.author} /> : <Avatar name="?" />}
        <strong>
          <PersonName person={c.author} fallback="Deleted user" />
        </strong>
        {c.author && agents?.has(c.author.id) && <span className={ui.hint}>via agent</span>}
        <time dateTime={c.createdAt} title={fullDate(c.createdAt)} className={ui.hint}>
          {relativeTime(c.createdAt)}
        </time>
        {c.editedAt && <span className={ui.hint}>(edited)</span>}
        {card && resolved && (
          <span className={ui.hint}>Resolved by {c.resolvedBy?.name ?? 'a deleted user'}</span>
        )}
      </div>
      {mode === 'edit' ? (
        <form
          onSubmit={async (e) => {
            e.preventDefault();
            setError(null);
            try {
              await edit.mutateAsync({ id: c.id, body: draft.trim() });
              setMode('view');
            } catch (err) {
              setError(errorMessage(err));
            }
          }}
        >
          <label className="sr-only" htmlFor={`edit-${c.id}`}>
            Edit comment
          </label>
          {mdEdit.toolbar}
          <textarea
            id={`edit-${c.id}`}
            ref={editRef}
            className={ui.textarea}
            value={draft}
            autoFocus
            onChange={emoEdit.onChange}
            onSelect={mdEdit.onSelect}
            {...mdEdit.inputProps}
            onKeyDown={(e) => {
              if (mdEdit.onKeyDown(e)) return;
              void emoEdit.onKeyDown(e);
            }}
          />
          {mdEdit.menu}
          {error && (
            <p role="alert" className={`${ui.banner} ${ui.errorBanner}`}>
              {error}
            </p>
          )}
          <div className={styles.composeBtns}>
            <button
              type="button"
              className={ui.btn}
              onClick={() => {
                setMode('view');
                setDraft(c.body);
              }}
            >
              Cancel
            </button>
            <button
              type="submit"
              className={`${ui.btn} ${ui.primary}`}
              disabled={edit.isPending || !draft.trim()}
            >
              Save
            </button>
          </div>
        </form>
      ) : (
        <Markdown
          text={shownBody}
          onToggleTask={
            mine
              ? async (next) => {
                  if (toggling.current) {
                    setError('Still saving the last change. Try again in a moment.');
                    return;
                  }
                  toggling.current = true;
                  setError(null);
                  setPending({ text: next, base: c.body });
                  try {
                    await edit.mutateAsync({ id: c.id, body: next });
                    await qc.invalidateQueries({ queryKey: keys.comments(org, identifier) });
                  } catch (err) {
                    setError(errorMessage(err));
                  } finally {
                    toggling.current = false;
                    setPending(null);
                  }
                }
              : undefined
          }
        />
      )}
      {mode !== 'edit' && (
        <ReactionBar target={{ kind: 'comment', id: c.id }} groups={c.reactions} label="Comment reactions" />
      )}
      {mode === 'view' && (
        <div className={styles.commentActions}>
          {!card && (
            <button
              type="button"
              className={`${ui.btn} ${ui.ghost}`}
              aria-label={`Reply to ${authorName}`}
              onClick={() => setMode('reply')}
            >
              Reply
            </button>
          )}
          {card && (
            <button
              type="button"
              className={`${ui.btn} ${ui.ghost}`}
              disabled={resolve.isPending}
              onClick={() => void setResolved(!resolved)}
            >
              {resolved ? 'Reopen' : 'Resolve'}
            </button>
          )}
          {card && resolved && (
            <button
              type="button"
              className={`${ui.btn} ${ui.ghost}`}
              aria-expanded="true"
              onClick={() => setShown(false)}
            >
              Fold
            </button>
          )}
          <Menu
            label="More comment actions"
            align="right"
            hideChevron
            trigger={<span aria-hidden="true">···</span>}
            triggerClassName={`${ui.btn} ${ui.ghost}`}
            items={[
              { label: 'Create issue from comment', onSelect: () => void makeIssue(false) },
              { label: 'Create sub-issue from comment', onSelect: () => void makeIssue(true) },
              { label: copied ? 'Link copied' : 'Copy link', onSelect: () => void copyLink() },
            ]}
          />
          {mine && (
            <>
              <button
                type="button"
                className={`${ui.btn} ${ui.ghost}`}
                onClick={() => {
                  setDraft(shownBody);
                  setMode('edit');
                }}
              >
                Edit
              </button>
              <button
                type="button"
                className={`${ui.btn} ${ui.ghost} ${ui.danger}`}
                onClick={() => setMode('delete')}
              >
                Delete
              </button>
            </>
          )}
        </div>
      )}
      {mode === 'delete' && (
        <div className={ui.banner} role="alertdialog" aria-label="Confirm delete">
          <span>Delete this comment{node.children.length ? ' and its replies' : ''}?</span>
          <button
            type="button"
            className={`${ui.btn} ${ui.danger}`}
            disabled={del.isPending}
            onClick={async () => {
              setError(null);
              try {
                await del.mutateAsync(c.id);
              } catch (err) {
                setError(
                  err instanceof ApiError && err.status === 403
                    ? 'You can only delete a comment whose replies are all yours.'
                    : errorMessage(err),
                );
                setMode('view');
              }
            }}
          >
            Delete
          </button>
          <button type="button" className={ui.btn} onClick={() => setMode('view')}>
            Keep
          </button>
        </div>
      )}
      {mode !== 'edit' && error && (
        <p role="alert" className={`${ui.banner} ${ui.errorBanner}`}>
          {error}
        </p>
      )}
      {mode === 'reply' && (
        <Compose
          identifier={identifier}
          parentId={c.id}
          onDone={() => setMode('view')}
          autoFocus
          label="Write a reply"
        />
      )}
      {node.children.length > 0 && (
        <ul className={styles.thread}>
          {node.children.map((ch) => (
            <CommentItem key={ch.c.id} node={ch} identifier={identifier} agents={agents} />
          ))}
        </ul>
      )}
      {card && mode === 'view' && (
        <button
          type="button"
          className={detail.replyRow}
          aria-label={`Leave a reply to ${authorName}`}
          onClick={() => setMode('reply')}
        >
          Leave a reply…
        </button>
      )}
    </ItemShell>
  );
}

/** Every reply below a node, at any depth. */
function countReplies(n: Node): number {
  return n.children.reduce((sum, ch) => sum + 1 + countReplies(ch), 0);
}

/** Whether the hash `#comment-<id>` names a reply below the node. */
function hasReply(n: Node, hash: string): boolean {
  return n.children.some((ch) => hash === `#comment-${ch.c.id}` || hasReply(ch, hash));
}
