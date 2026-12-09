import { screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it } from 'vitest';
import { baseRoutes, mockApi } from '../../test/mockApi';
import { renderApp } from '../../test/render';
import { DATES_WARNING, parseMapLines, resultLines } from './importFileText';
import { searchSettings, settingsPages } from './settingsPages';

// LAUN-320: the file import page (decisions-T102).

const RESULT = {
  mode: 'dry_run',
  dryRun: true,
  committed: false,
  idempotent: false,
  team: 'ORB',
  rows: 3,
  created: 2,
  skipped: 0,
  updated: 0,
  unchanged: 0,
  updateRefused: 0,
  errors: 1,
  assigned: 1,
  labelled: 1,
  parentsSet: 0,
  unmatchedAssignees: { count: 1, values: ['Jane D'] },
  unmatchedStates: { count: 0, values: [] },
  missingLabels: { count: 0, values: [] },
  labelsCreated: 0,
  altIdsSkipped: 0,
  parentsUnresolved: 0,
  parentsDropped: 0,
  priorityUnknown: 0,
  dueDateInvalid: 0,
  estimateInvalid: 0,
  titlesCut: 0,
  descriptionsCut: 0,
  datesSet: 0,
  datesInvalid: 0,
  commentsCreated: 0,
  commentsCut: 0,
  commentsDropped: 0,
  unmatchedCommentAuthors: { count: 0, values: [] },
  states: [{ value: 'Open', state: 'Todo', how: 'type', rows: 2 }],
  rowErrors: [{ line: 4, reason: 'the title is empty' }],
  format: 'csv',
  source: 'csv',
  columnsUsed: ['ID', 'Title'],
  columnsIgnored: ['Sprint'],
};

function server(role: 'admin' | 'member' = 'admin') {
  let n = 0;
  return mockApi({
    ...baseRoutes(),
    'GET /api/v1/auth/session': () => ({
      json: {
        user: { id: 'u1', username: 'chen', name: 'Chen', email: 'chen@example.com', isPlatformAdmin: false },
        orgs: [{ id: 'o1', slug: 'orbit', name: 'Orbit', role }],
        csrfToken: 'csrf-test',
      },
    }),
    'POST /api/v1/orgs/:org/import/file': () => {
      // The multipart body is not parsed here: the third call is the real import.
      n += 1;
      const mode = n >= 3 ? 'import' : 'dry_run';
      return { json: { ...RESULT, mode, dryRun: mode === 'dry_run', committed: mode === 'import' } };
    },
  });
}

describe('the settings entry', () => {
  it('is an admin page with keywords', () => {
    const page = settingsPages.find((p) => p.path === 'import-file');
    expect(page).toMatchObject({ label: 'Import from a file', access: 'admin' });
    expect(searchSettings(settingsPages, 'jira').map((h) => h.page.path)).toContain('import-file');
  });
  it('warns about automations when the file sets dates', () => {
    expect(resultLines({ ...RESULT, datesSet: 0 } as never)).not.toContain(DATES_WARNING);
    expect(resultLines({ ...RESULT, datesSet: 2 } as never)).toContain(DATES_WARNING);
    expect(DATES_WARNING).toContain('count the import time as recent activity');
  });
  it('parses map lines', () => {
    expect(parseMapLines('On Hold = Backlog\nbad line\n=x\nA=B=C\n')).toEqual({
      'On Hold': 'Backlog',
      A: 'B=C',
    });
  });
});

describe('the page', () => {
  it('a member sees the notice and no import call is made', async () => {
    const api = server('member');
    renderApp('/orbit/settings/import-file');
    expect(await screen.findByRole('heading', { name: 'You need admin access.' })).toBeInTheDocument();
    expect(api.calls.some((c) => c.url.pathname.includes('/import/'))).toBe(false);
  });

  it('Import is off until a preview of the same file, and a change turns it off again', async () => {
    const api = server();
    const user = userEvent.setup();
    renderApp('/orbit/settings/import-file');
    const file = new File(['id,title\n1,One\n'], 'a.csv', { type: 'text/csv' });
    await user.upload(await screen.findByLabelText('File'), file);
    const importBtn = screen.getByRole('button', { name: 'Import' });
    expect(importBtn).toBeDisabled();

    await user.click(screen.getByRole('button', { name: 'Preview' }));
    expect(await screen.findByTestId('file-result')).toHaveTextContent('Would create 2 issues in ORB');
    expect(screen.getByTestId('file-result')).toHaveTextContent('Line 4: the title is empty');
    expect(screen.getByTestId('file-result')).toHaveTextContent('Jane D');
    expect(screen.getByTestId('no-id-warning')).toBeInTheDocument();
    expect(screen.getByTestId('file-result')).toHaveAttribute('aria-live', 'polite');
    await waitFor(() => expect(importBtn).toBeEnabled());

    await user.selectOptions(screen.getByLabelText('Format'), 'jira');
    expect(importBtn).toBeDisabled();
    await user.click(screen.getByRole('button', { name: 'Preview' }));
    await waitFor(() => expect(importBtn).toBeEnabled());

    await user.click(importBtn);
    await waitFor(() => expect(screen.getByTestId('file-result')).toHaveTextContent('The issues are saved.'));
    const posts = api.calls.filter((c) => c.method === 'POST' && c.url.pathname.endsWith('/import/file'));
    expect(posts).toHaveLength(3);
    expect(posts.every((c) => !c.headers.has('idempotency-key'))).toBe(true);
  });
});
