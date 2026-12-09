import { MoveExport } from '../MoveExport';
import styles from '../move.module.css';
import ui from '../../../styles/ui.module.css';

/** Anchor of the card; the `no_recent_dump` banner links to it. */
export const DOWNLOAD_ANCHOR = 'backup-download';

/**
 * "Download a backup now" (LAUN-350). It reuses the move export of decisions-T46: the same file, the same
 * passphrase rules. It writes no backup run and does not clear the `no_recent_dump` banner. No write freeze, so the
 * file is a snapshot at one moment.
 */
export function BackupDownload() {
  return (
    <MoveExport
      title="Download a backup now"
      sectionId={DOWNLOAD_ANCHOR}
      intro={
        <>
          <p className={ui.hint}>
            Use this when the server cannot make scheduled backups, for example on CapRover. The file is a
            move file. It holds every organisation, user, issue and setting of this install, with its secrets,
            as they were at one moment. It is not a scheduled backup: it does not add a run to the history and
            it does not clear the “no recent dump” warning. A passphrase protects the file. The passphrase is
            shown one time, after you make the file.
          </p>
          <ol className={styles.steps}>
            <li>Keep the file and the passphrase in two different safe places.</li>
            <li>To restore, install the same release on a fresh server and open its setup link at /setup.</li>
            <li>Choose “Restore from a move file”, pick the file and enter the passphrase.</li>
          </ol>
        </>
      }
      buttonLabel="Download backup"
      busyLabel="Making the file…"
      defaultAttach={false}
      attachHint="Attachments can make the file much bigger. Without them, files on issues are not in the backup."
    />
  );
}
