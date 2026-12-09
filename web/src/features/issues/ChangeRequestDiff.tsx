import { useState } from 'react';
import { errorMessage } from '../../api/errors';
import { useChangeRequestDiff } from '../../api/queries';
import type { DiffFile } from '../../api/types';
import { safeHttpUrl } from './changeText';
import detail from './detail.module.css';

// LAUN-333: the files of a linked change request. Everything here is text from the git host (paths and source
// code): plain text nodes only, never HTML or Markdown.

const STATUS_TEXT: Record<DiffFile['status'], string> = {
  added: 'Added',
  modified: 'Modified',
  removed: 'Removed',
  renamed: 'Renamed',
};

/** The class of one patch line; the sign is the first character. */
function lineClass(l: string): string {
  if (l.startsWith('@@')) return detail.diffHunk ?? '';
  if (l.startsWith('+')) return detail.diffAdd ?? '';
  if (l.startsWith('-')) return detail.diffDel ?? '';
  return '';
}

function File({ file, hostUrl }: { file: DiffFile; hostUrl: string | null }) {
  const [open, setOpen] = useState(false);
  const label = file.oldPath ? `${file.oldPath} → ${file.path}` : file.path;
  return (
    <li className={detail.diffFile}>
      <button
        type="button"
        className={detail.diffFileHead}
        aria-expanded={open}
        onClick={() => setOpen((v) => !v)}
      >
        <span className={detail.diffPath}>{label}</span>
        <span className={detail.crChip}>{STATUS_TEXT[file.status]}</span>
        <span className={detail.diffAdd}>+{file.additions}</span>
        <span className={detail.diffDel}>-{file.deletions}</span>
      </button>
      {open &&
        (file.patch ? (
          <pre className={detail.diffPatch} tabIndex={0} aria-label={`Changes in ${file.path}`}>
            {file.patch.split('\n').map((l, i) => (
              <span key={i} className={lineClass(l)}>
                {l}
                {'\n'}
              </span>
            ))}
          </pre>
        ) : (
          <p className={detail.crText}>
            No text diff for this file (binary, too large or left out by the host).
            {hostUrl && (
              <>
                {' '}
                <a href={hostUrl} target="_blank" rel="noreferrer noopener">
                  See it on the host<span className="sr-only"> (opens in a new tab)</span>
                </a>
              </>
            )}
          </p>
        ))}
    </li>
  );
}

/** The "Show changes" toggle of one request row. The read starts when the row is opened. */
export function ChangeRequestDiff({ issue, link }: { issue: string; link: string }) {
  const [open, setOpen] = useState(false);
  const q = useChangeRequestDiff(issue, link, open);
  const hostUrl = q.data ? safeHttpUrl(q.data.url) : null;
  return (
    <div className={detail.diffBlock}>
      <button
        type="button"
        className={detail.diffToggle}
        aria-expanded={open}
        onClick={() => setOpen((v) => !v)}
      >
        {open ? 'Hide changes' : 'Show changes'}
      </button>
      {open && q.isLoading && <p className={detail.crText}>Loading changes…</p>}
      {open && q.isError && (
        <p role="alert" className={detail.crText}>
          {errorMessage(q.error)}{' '}
          <button type="button" className={detail.diffToggle} onClick={() => void q.refetch()}>
            Try again
          </button>
        </p>
      )}
      {open && q.data && (
        <>
          {q.data.files.length === 0 ? (
            <p className={detail.crText}>This request changes no files.</p>
          ) : (
            <ul className={detail.diffList}>
              {q.data.files.map((f) => (
                <File key={`${f.oldPath ?? ''}>${f.path}`} file={f} hostUrl={hostUrl} />
              ))}
            </ul>
          )}
          {q.data.truncated && (
            <p className={detail.crText}>
              Some files or text are left out (too many files, or too much text).
              {hostUrl && (
                <>
                  {' '}
                  <a href={hostUrl} target="_blank" rel="noreferrer noopener">
                    See all on the host<span className="sr-only"> (opens in a new tab)</span>
                  </a>
                </>
              )}
            </p>
          )}
        </>
      )}
    </div>
  );
}
