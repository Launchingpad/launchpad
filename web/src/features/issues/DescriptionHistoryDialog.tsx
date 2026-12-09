import { useMemo, useRef, useState } from 'react';
import {
  useClearDescriptionHistory,
  useDescriptionVersion,
  useDescriptionVersions,
  useRestoreDescriptionVersion,
} from '../../api/descriptionVersions';
import { ApiError } from '../../api/errors';
import type { Issue } from '../../api/types';
import { lineDiff } from '../../lib/lineDiff';
import { fullDate, relativeTime } from '../../lib/time';
import { useIsOrgAdmin } from '../settings/access';
import { Dialog } from '../../ui/Dialog';
import { Spinner } from '../../ui/States';
import ui from '../../styles/ui.module.css';
import detail from './detail.module.css';

export function restoreErrorText(err: unknown): string {
  if (err instanceof ApiError) {
    if (err.status === 0) return 'Could not reach the server. Check your connection and try again.';
    if (err.status === 403) return 'You need write access to restore a version.';
    if (err.status === 404) return 'This version is gone. Pick another one.';
    if (err.status === 429) return 'Too many requests. Wait a moment and try again.';
  }
  return 'Could not restore this version. Try again.';
}

export function clearErrorText(err: unknown): string {
  if (err instanceof ApiError) {
    if (err.status === 0) return 'Could not reach the server. Check your connection and try again.';
    if (err.status === 403) return 'You need admin access to clear the history.';
    if (err.status === 404) return 'This issue is gone. Reload the page.';
    if (err.status === 429) return 'Too many requests. Wait a moment and try again.';
  }
  return 'Could not clear the history. Try again.';
}

function sizeText(bytes: number): string {
  return bytes < 1024 ? `${bytes} B` : `${(bytes / 1024).toFixed(bytes < 10240 ? 1 : 0)} KB`;
}

const MARK = { add: '+', del: '-', same: ' ' } as const;
const MARK_WORD = { add: 'Added', del: 'Removed', same: 'Unchanged' } as const;

/**
 * Earlier versions of the description (LAUN-262, decisions-T75). The list is a listbox (arrow keys move the
 * selection). The right side shows what a restore would change: the live text against the chosen version, line
 * by line, with a +/- marker so colour is not the only cue. Restore is a normal edit and adds a new version, so it
 * needs no confirmation. Text is shown as plain text.
 */
export function DescriptionHistoryDialog({ issue, onClose }: { issue: Issue; onClose: () => void }) {
  const list = useDescriptionVersions(issue.identifier);
  const [picked, setPicked] = useState<string | null>(null);
  const items = useMemo(() => list.data ?? [], [list.data]);
  // The default is the version before the live one: what the last edit replaced.
  const selected =
    picked && items.some((v) => v.id === picked) ? picked : ((items[1] ?? items[0])?.id ?? null);
  const one = useDescriptionVersion(issue.identifier, selected);
  const restore = useRestoreDescriptionVersion(issue.identifier);
  const [error, setError] = useState<string | null>(null);
  const [clearError, setClearError] = useState<string | null>(null);
  const sent = useRef(false);
  const clearSent = useRef(false);
  const isAdmin = useIsOrgAdmin();
  const clear = useClearDescriptionHistory(issue.identifier);
  const [confirming, setConfirming] = useState(false);
  const live = items[0]?.id === selected;
  const text = one.data?.description;
  const diff = useMemo(
    () => (text === undefined ? null : lineDiff(issue.description, text)),
    [issue.description, text],
  );
  const same = text !== undefined && text === issue.description;
  const optionRefs = useRef<Map<string, HTMLLIElement>>(new Map());

  const move = (to: number) => {
    const v = items[Math.min(items.length - 1, Math.max(0, to))];
    if (!v) return;
    setPicked(v.id);
    optionRefs.current.get(v.id)?.focus();
  };

  const closeConfirm = () => {
    setClearError(null);
    setConfirming(false);
  };

  const confirmDialog = confirming && (
    <Dialog title={`Clear the history of ${issue.identifier}?`} width={480} onClose={closeConfirm}>
      <p>
        This deletes every earlier version of the description of {issue.identifier} for good. Only the current
        text stays. You cannot undo it, and nobody can restore the old text.
      </p>
      {clearError && (
        <p role="alert" className={`${ui.banner} ${ui.errorBanner}`}>
          {clearError}
        </p>
      )}
      <div className={detail.dialogFooter}>
        <button type="button" className={`${ui.btn} ${ui.ghost}`} onClick={closeConfirm} data-autofocus>
          Cancel
        </button>
        <button
          type="button"
          className={`${ui.btn} ${ui.dangerSolid}`}
          disabled={clear.isPending}
          onClick={() => {
            if (clearSent.current) return;
            clearSent.current = true;
            setClearError(null);
            clear.mutate(undefined, {
              onSuccess: onClose,
              onError: (e) => {
                clearSent.current = false;
                setClearError(clearErrorText(e));
              },
            });
          }}
        >
          {clear.isPending ? 'Clearing…' : 'Clear history'}
        </button>
      </div>
    </Dialog>
  );

  return (
    <>
      <Dialog title={`Description history of ${issue.identifier}`} width={860} onClose={onClose}>
        {list.isPending && <Spinner />}
        {list.isError && (
          <p role="alert" className={`${ui.banner} ${ui.errorBanner}`}>
            Could not load the history. Close this and try again.
          </p>
        )}
        {list.data && items.length === 0 && <p>This description has no earlier versions yet.</p>}
        {items.length > 0 && (
          <div className={detail.histBody}>
            <ul role="listbox" aria-label="Versions, newest first" className={detail.histList}>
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
                  className={`${detail.histItem} ${v.id === selected ? detail.histItemOn : ''}`}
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
                  <span className={detail.histWho}>
                    {v.author ? v.author.name || v.author.username : 'Earlier version'}
                    {i === 0 && <span className={detail.histTag}> (current)</span>}
                  </span>
                  <span className={detail.histMeta} title={fullDate(v.createdAt)}>
                    {relativeTime(v.createdAt)} · {sizeText(v.sizeBytes)}
                  </span>
                </li>
              ))}
            </ul>
            <div className={detail.histPane}>
              {one.isPending && selected !== null && <Spinner />}
              {one.isError && (
                <p role="alert" className={`${ui.banner} ${ui.errorBanner}`}>
                  Could not load this version.
                </p>
              )}
              {diff && (
                <>
                  <p className={detail.histNote} id="hist-note">
                    {live || same
                      ? 'This is the current text.'
                      : 'Changes if you restore this version: red lines go, green lines come back.'}
                  </p>
                  <div className={detail.histDiff} role="region" aria-labelledby="hist-note" tabIndex={0}>
                    {diff.map((l, i) => (
                      <div key={i} className={`${detail.histLine} ${detail[`hist_${l.kind}`]}`}>
                        <span aria-hidden="true" className={detail.histMark}>
                          {MARK[l.kind]}
                        </span>
                        <span className="sr-only">{MARK_WORD[l.kind]}: </span>
                        {l.text === '' ? ' ' : l.text}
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
        <div className={detail.dialogFooter}>
          {isAdmin && items.length > 1 && (
            <button
              type="button"
              className={`${ui.btn} ${ui.ghost}`}
              onClick={() => {
                setClearError(null);
                setConfirming(true);
              }}
            >
              Clear history
            </button>
          )}
          <button type="button" className={`${ui.btn} ${ui.ghost}`} onClick={onClose}>
            Close
          </button>
          {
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
          }
        </div>
      </Dialog>
      {confirmDialog}
    </>
  );
}
