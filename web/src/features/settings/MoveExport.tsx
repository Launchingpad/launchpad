import { useEffect, useId, useRef, useState, type ReactNode } from 'react';
import { apiBase } from '../../env';
import { startMoveExport } from '../../api/queries';
import type { components } from '../../api/schema';
import { isDownloadPath, moveExportError } from './moveText';
import { Dialog } from '../../ui/Dialog';
import { SettingsCard, SettingsSection } from './SettingsParts';
import styles from './move.module.css';
import ui from '../../styles/ui.module.css';

type Started = components['schemas']['MoveExportStarted'];

/**
 * The move export flow, shared by Settings, Platform, Move server and the Backups page (LAUN-350). The passphrase
 * of an export is shown ONCE. It lives in the state of `ExportResult` only: not in the query cache (a plain
 * function makes the call), not in storage, not in a URL, not in a log. Leaving the page unmounts it.
 */
export function MoveExport({
  title,
  sectionId,
  intro,
  buttonLabel,
  busyLabel,
  defaultAttach,
  attachHint,
  onMade,
  children,
}: {
  title: string;
  sectionId?: string;
  intro: ReactNode;
  buttonLabel: string;
  busyLabel: string;
  defaultAttach: boolean;
  attachHint: string;
  /** Called when the server accepted the request (the passphrase dialog opens). */
  onMade?: () => void;
  /** Rendered between the passphrase dialog and the form card. */
  children?: ReactNode;
}) {
  const attachId = useId();
  const [attach, setAttach] = useState(defaultAttach);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [started, setStarted] = useState<Started | null>(null);

  const inFlight = useRef(false);
  async function make() {
    if (inFlight.current) return;
    inFlight.current = true;
    setBusy(true);
    setError(null);
    try {
      const r = await startMoveExport(attach);
      setStarted(r);
      onMade?.();
    } catch (err) {
      setError(moveExportError(err));
    } finally {
      inFlight.current = false;
      setBusy(false);
    }
  }

  return (
    <>
      {started && <ExportResult started={started} onDone={() => setStarted(null)} />}
      {children}
      {!started && (
        <SettingsSection title={title} id={sectionId}>
          <SettingsCard padded>
            {intro}
            <div className={styles.check}>
              <input
                id={attachId}
                type="checkbox"
                checked={attach}
                onChange={(e) => setAttach(e.target.checked)}
              />
              <label htmlFor={attachId}>Include attachments</label>
            </div>
            <span className={ui.hint}>{attachHint}</span>
            {error && (
              <p role="alert" className={`${ui.banner} ${ui.errorBanner}`}>
                {error}
              </p>
            )}
            <div className={styles.actions}>
              <button
                type="button"
                className={`${ui.btn} ${ui.primary}`}
                disabled={busy}
                onClick={() => void make()}
              >
                {busy ? busyLabel : buttonLabel}
              </button>
            </div>
          </SettingsCard>
        </SettingsSection>
      )}
    </>
  );
}

function startDownload(path: string, filename: string): boolean {
  // Only the export route of this server, one ticket segment. The ticket in the path is single use.
  if (!isDownloadPath(path)) return false;
  const a = document.createElement('a');
  a.href = `${apiBase()}${path}`;
  a.download = filename;
  a.rel = 'noopener';
  a.style.display = 'none';
  document.body.appendChild(a);
  a.click();
  a.remove();
  return true;
}

function ExportResult({ started, onDone }: { started: Started; onDone: () => void }) {
  const [saved, setSaved] = useState(false);
  const [nudge, setNudge] = useState(false);
  const [copyNote, setCopyNote] = useState<string | null>(null);
  const [downloadNote, setDownloadNote] = useState<string | null>(null);
  const { passphrase, downloadPath, filename } = started;

  // Start the download once, when the passphrase appears. The ticket works one time.
  const began = useRef(false);
  useEffect(() => {
    if (began.current) return;
    began.current = true;
    if (!startDownload(downloadPath, filename))
      setDownloadNote('The download did not start. Close this window and make a new file.');
  }, [downloadPath, filename]);

  // The server never shows the passphrase again, so warn before the page closes.
  useEffect(() => {
    const warn = (e: BeforeUnloadEvent) => e.preventDefault();
    window.addEventListener('beforeunload', warn);
    return () => window.removeEventListener('beforeunload', warn);
  }, []);

  async function copy() {
    try {
      await navigator.clipboard.writeText(passphrase);
      setCopyNote('Copied.');
    } catch {
      setCopyNote('Could not copy. Select the passphrase and copy it by hand.');
    }
  }

  // The copy-once dialog (web-decisions, API tokens #5): Escape, the close button and a click outside cannot close
  // it before the person confirms they saved the passphrase.
  function close() {
    if (saved) onDone();
    else setNudge(true);
  }

  return (
    <Dialog
      title="Save your passphrase"
      width={560}
      onClose={close}
      footer={
        <button type="button" className={`${ui.btn} ${ui.primary}`} disabled={!saved} onClick={onDone}>
          Done
        </button>
      }
    >
      <p role="alert" className={`${ui.banner} ${ui.errorBanner}`}>
        Save this passphrase now. It is shown one time and cannot be found again. Keep it apart from the file.
      </p>
      <code className={styles.secretBox} data-testid="move-passphrase">
        {passphrase}
      </code>
      <div className={styles.actions}>
        <button type="button" className={ui.btn} data-autofocus onClick={() => void copy()}>
          Copy passphrase
        </button>
        {copyNote && (
          <span role="status" className={ui.hint}>
            {copyNote}
          </span>
        )}
      </div>
      <p className={ui.hint} role="status">
        {downloadNote ??
          `The download of ${filename} starts now. The link works one time and ends in 5 minutes. If the download fails, close this window and make a new file.`}
      </p>
      <label className={styles.check}>
        <input
          type="checkbox"
          checked={saved}
          onChange={(e) => {
            setSaved(e.target.checked);
            setNudge(false);
          }}
        />
        <span>I saved the passphrase in a safe place.</span>
      </label>
      <p role="status" className={ui.hint}>
        {nudge ? 'Tick the box when you saved the passphrase. Then you can close this window.' : ''}
      </p>
    </Dialog>
  );
}
