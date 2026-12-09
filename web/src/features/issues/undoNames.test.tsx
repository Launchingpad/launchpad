import { fireEvent, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it } from 'vitest';
import { DEFAULT_PREFS } from '../../lib/prefs';
import { stubBoardLayout } from '../../test/boardLayout';
import { members } from '../../test/mockApi';
import { allStates, card, setServerStates, undoServer } from '../../test/undoServer';
import { renderApp } from '../../test/render';
import { resetDragged } from './cardLink';

// LAUN-352: the words of the undo and redo toast name the assignee as the viewer chose (decisions-T95 #2).

let restore: () => void;
beforeEach(() => {
  setServerStates(allStates);
  localStorage.clear();
  document.cookie = 'odt_csrf=csrf-test; path=/';
  restore = stubBoardLayout();
  resetDragged();
});
afterEach(() => restore());

describe.each([
  ['username', 'Chen', 'chen'],
  ['full', 'Chen', 'Chen'],
  ['full', '', 'chen'],
])('undo toast in %s mode, member name %j', (mode, name, shown) => {
  it(`says "assigned ORB-1 to ${shown}"`, async () => {
    const s = undoServer([card(1, 'Todo')], {
      routes: {
        'GET /api/v1/me/preferences': () => ({ json: { ...DEFAULT_PREFS, nameDisplay: mode } }),
        'GET /api/v1/orgs/:org/users': () => ({
          json: {
            items: members.map((m) => ({ ...m, name: m.username === 'chen' ? name : m.name })),
            nextCursor: null,
          },
        }),
      },
    });
    const user = userEvent.setup();
    renderApp('/orbit/issues?view=board');
    await screen.findByText('Card 1');
    fireEvent.mouseDown(document.querySelector('[data-issue-id="i1"]') as HTMLElement);
    await user.keyboard('a');
    const dialog = await screen.findByRole('dialog', { name: 'Assign to' });
    await user.click(await within(dialog).findByRole('option', { name: new RegExp(`^${shown}`) }));
    await waitFor(() => expect(s.patches()).toHaveLength(1));
    await new Promise((r) => setTimeout(r, 330));
    fireEvent.keyDown(document.body, { key: 'z', ctrlKey: true });
    const undone = await screen.findByText('Undone: unassigned ORB-1');
    fireEvent.click(
      within(undone.closest('[role="status"]') as HTMLElement).getByRole('button', { name: 'Redo' }),
    );
    expect(await screen.findByText(`Redone: assigned ORB-1 to ${shown}`)).toBeInTheDocument();
  });
});
