import { useUi } from './ui-context';
import { Dialog } from '../../ui/Dialog';
import styles from './shell.module.css';

const ROWS: [string, string][] = [
  ['⌘/Ctrl K', 'Command palette'],
  ['Alt F', 'On a project or team page: add or remove the favorite'],
  ['Alt Shift ↑ / ↓', 'In the sidebar: move a favorite'],
  ['C', 'Create issue'],
  ['Shift C', 'Create an issue from a template (opens the Template picker)'],
  ['J / K', 'Move down / up the list'],
  ['Enter', 'Open the focused issue'],
  ['E', 'In the inbox: archive (or unarchive) the focused notification'],
  ['U', 'In the inbox: mark the focused notification read or unread'],
  ['Shift R', 'In the inbox: mark all read (the shown rows, with the Priority tab or a search)'],
  ['Shift S', 'In the inbox: unsubscribe from the issue of the focused row'],
  ['/', 'In the inbox: search'],
  ['G then I', 'Open the inbox'],
  ['X', 'Select or unselect the focused issue'],
  ['S', 'Change status'],
  ['A', 'Assign'],
  ['L', 'Toggle label'],
  ['P', 'Set priority'],
  ['Shift S / Shift U', 'Subscribe / unsubscribe the selected (or focused) issues'],
  ['⌘/Ctrl Enter', 'Create the issue (in the create dialog)'],
  ['S P A L', 'In the create dialog: open Status, Priority, Assignee, Labels'],
  [
    '⌘/Ctrl Z',
    'On the board or the list: undo your last change (move, create, status, priority, assignee, labels)',
  ],
  ['⌘/Ctrl Shift Z', 'On the board or the list: redo (Ctrl Y too, not on a Mac)'],
  ['Esc', 'Close a popover, then a dialog; clear selection; go back'],
  ['Alt K / Alt J', 'On a cycle page: the next / the previous cycle'],
  ['?', 'Show this help'],
];

export function ShortcutHelp() {
  const { helpOpen, setHelpOpen } = useUi();
  if (!helpOpen) return null;
  return (
    <Dialog title="Keyboard shortcuts" onClose={() => setHelpOpen(false)} width={460}>
      <table className={styles.keys}>
        <tbody>
          {ROWS.map(([k, d]) => (
            <tr key={k}>
              <th scope="row">
                <kbd>{k}</kbd>
              </th>
              <td>{d}</td>
            </tr>
          ))}
        </tbody>
      </table>
      <p style={{ color: 'var(--muted)' }}>Shortcuts do not fire while you type in a field.</p>
    </Dialog>
  );
}
