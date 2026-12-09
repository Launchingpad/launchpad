import { useState } from 'react';
import { useIsPlatformAdmin } from './access';
import { MoveExport } from './MoveExport';
import { NoAccess, SettingsCard, SettingsPage, SettingsSection } from './SettingsParts';
import styles from './move.module.css';
import ui from '../../styles/ui.module.css';

/** Settings, Platform, Move server (decisions-T46, LAUN-250). The export flow is in `MoveExport`. */
export function MoveServerPage() {
  const platformAdmin = useIsPlatformAdmin();
  if (!platformAdmin) {
    return (
      <NoAccess
        title="You need platform admin access."
        hint="Only the person who runs this install can open this page."
      />
    );
  }
  return <MoveServerView />;
}

function MoveServerView() {
  const [made, setMade] = useState(false);
  return (
    <SettingsPage
      title="Move server"
      description="Make one encrypted file with all data of this install, to load it on a new server."
      wide
    >
      <MoveExport
        title="Make a move file"
        intro={
          <p className={ui.hint}>
            The file holds every organisation, user, issue and setting of this install, with its secrets. A
            passphrase protects it. The passphrase is shown one time, after you make the file.
          </p>
        }
        buttonLabel="Make move file"
        busyLabel="Making the file…"
        defaultAttach
        attachHint="Attachments can make the file much bigger. Without them, files on issues are not moved."
        onMade={() => setMade(true)}
      >
        {made && <NextSteps />}
      </MoveExport>
    </SettingsPage>
  );
}

function NextSteps() {
  return (
    <SettingsSection title="Next steps">
      <SettingsCard padded>
        <ol className={styles.steps}>
          <li>
            Install the same release on the new server. The file loads only into the same release as the one
            that made it.
          </li>
          <li>Open the setup link of the new server and choose “Restore from a move file”.</li>
          <li>Point your DNS or proxy at the new server.</li>
          <li>
            Update your git webhooks, MCP clients and mobile clients to the new address. Check the settings of
            each.
          </li>
          <li>
            Stop using this server. Anything written here after the export is NOT in the file and is lost when
            you switch.
          </li>
        </ol>
      </SettingsCard>
    </SettingsSection>
  );
}
