import { useMemo, useRef, useState } from 'react';
import {
  useDocumentVersion,
  useDocumentVersions,
  useRestoreDocumentVersion,
} from '../../api/documentVersions';
import { ApiError } from '../../api/errors';
import { lineDiff } from '../../lib/lineDiff';
import { fullDate, relativeTime } from '../../lib/time';
import { Dialog } from '../../ui/Dialog';
import { Spinner } from '../../ui/States';
import ui from '../../styles/ui.module.css';
import css from './documents.module.css';

export function restoreErrorText(err: unknown): string {
  if (err instanceof ApiError) {
    if (err.status === 0) return 'Could not reach the server. Check your connection and try again.';
    if (err.status === 403) return 'You need write access to restore a version.';
    if (err.status === 404) return 'This version is gone. Pick another one.';
    if (err.status === 429) return 'Too many requests. Wait a moment and try again.';
  }
  return 'Could not restore this version. Try again.';
}

function sizeText(bytes: number): string {
  return bytes < 1024 ? `${bytes} B` : `${(bytes / 1024).toFixed(bytes < 10240 ? 1 : 0)} KB`;
}

const MARK = { add: '+', del: '-', same: ' ' } as const;
const MARK_WORD = { add: 'Added', del: 'Removed', same: 'Unchanged' } as const;

/**
 * Earlier versions of a document (LAUN-303, decisions-T117). The list is a listbox (arrow keys move the
 * selection). The right side shows what a restore would change: the live title and text against the chosen
 * version, line by line, with a +/- marker so colour is not the only cue. A restore is a normal edit and adds a
 * new version, so it needs no confirmation. Text is shown as plain text. The document page that opens this
 * dialog comes with the editor ticket (LAUN-290).
 */
export function DocumentHistoryDialog({
  doc,
  onClose,
}: {
  doc: { slug: string; title: string; content: string };
  onClose: () => void;
}) {
  const list = useDocumentVersions(doc.slug);
  const [picked, setPicked] = useState<string | null>(null);
  const items = useMemo(() => list.data ?? [], [list.data]);
  // The default is the version before the live one: what the last edit replaced.
  const selected =
    picked && items.some((v) => v.id === picked) ? picked : ((items[1] ?? items[0])?.id ?? null);
  const one = useDocumentVersion(doc.slug, selected);
  const restore = useRestoreDocumentVersion(doc.slug);
  const [error, setError] = useState<string | null>(null);
  const sent = useRef(false);
  const live = items[0]?.id === selected;
  const text = one.data?.content;
  const title = one.data?.title;
  // The title is the first line of the compared text, so a rename shows in the same diff.
  const diff = useMemo(
    () =>
      text === undefined || title === undefined
        ? null
        : lineDiff(`${doc.title}\n${doc.content}`, `${title}\n${text}`),
    [doc.title, doc.content, text, title],
  );
  const same = text !== undefined && text === doc.content && title === doc.title;
  const optionRefs = useRef<Map<string, HTMLLIElement>>(new Map());

  const move = (to: number) => {
    const v = items[Math.min(items.length - 1, Math.max(0, to))];
    if (!v) return;
    setPicked(v.id);
    optionRefs.current.get(v.id)?.focus();
  };

  return (
    <Dialog title={`History of ${doc.title}`} width={860} onClose={onClose}>
      {list.isPending && <Spinner />}
      {list.isError && (
        <p role="alert" className={`${ui.banner} ${ui.errorBanner}`}>
          Could not load the history. Close this and try again.
        </p>
      )}
      {list.data && items.length === 0 && <p>This document has no earlier versions yet.</p>}
      {items.length > 0 && (
        <div className={css.histBody}>
          <ul role="listbox" aria-label="Versions, newest first" className={css.histList}>
            {items.map((v, i) => (
              <li
                key={v.id}
                ref={(el) => {
                  if (el) optionRefs.current.set(v.id, el);
                  else optionRefs.current.delete(v.id);
                }}
                role="option"
                aria-selected={v.id === selected}
                tabIndex={v.id === selected ? 0 : -1}
                className={`${css.histItem} ${v.id === selected ? css.histItemOn : ''}`}
                onClick={() => setPicked(v.id)}
                onKeyDown={(e) => {
                  const to =
                    e.key === 'ArrowDown'
                      ? i + 1
                      : e.key === 'ArrowUp'
                        ? i - 1
                        : e.key === 'Home'
                          ? 0
                          : e.key === 'End'
                            ? items.length - 1
                            : null;
                  if (to === null) return;
                  e.preventDefault();
                  move(to);
                }}
              >
                <span className={css.histWho}>
                  {v.author ? v.author.name || v.author.username : 'Earlier version'}
                  {i === 0 && <span className={css.histTag}> (current)</span>}
                </span>
                <span className={css.histMeta} title={fullDate(v.createdAt)}>
                  {relativeTime(v.createdAt)} · {sizeText(v.sizeBytes)}
                </span>
              </li>
            ))}
          </ul>
          <div className={css.histPane}>
            {one.isPending && selected !== null && <Spinner />}
            {one.isError && (
              <p role="alert" className={`${ui.banner} ${ui.errorBanner}`}>
                Could not load this version.
              </p>
            )}
            {diff && (
              <>
                <p className={css.histNote} id="doc-hist-note">
                  {live || same
                    ? 'This is the current text.'
                    : 'Changes if you restore this version: red lines go, green lines come back. The first line is the title.'}
                </p>
                <div className={css.histDiff} role="region" aria-labelledby="doc-hist-note" tabIndex={0}>
                  {diff.map((l, i) => (
                    <div key={i} className={`${css.histLine} ${css[`hist_${l.kind}`]}`}>
                      <span aria-hidden="true" className={css.histMark}>
                        {MARK[l.kind]}
                      </span>
                      <span className="sr-only">{MARK_WORD[l.kind]}: </span>
                      {l.text === '' ? ' ' : l.text}
                    </div>
                  ))}
                </div>
              </>
            )}
          </div>
        </div>
      )}
      {error && (
        <p role="alert" className={`${ui.banner} ${ui.errorBanner}`}>
          {error}
        </p>
      )}
      <div className={css.dialogFooter}>
        <button type="button" className={`${ui.btn} ${ui.ghost}`} onClick={onClose}>
          Close
        </button>
        <button
          type="button"
          className={`${ui.btn} ${ui.primary}`}
          disabled={selected === null || live || same || one.data === undefined || restore.isPending}
          onClick={() => {
            if (selected === null || sent.current) return;
            sent.current = true;
            setError(null);
            restore.mutate(selected, {
              onSuccess: onClose,
              onError: (e) => {
                sent.current = false;
                setError(restoreErrorText(e));
              },
            });
          }}
        >
          {restore.isPending ? 'Restoring…' : 'Restore this version'}
        </button>
      </div>
    </Dialog>
  );
}
