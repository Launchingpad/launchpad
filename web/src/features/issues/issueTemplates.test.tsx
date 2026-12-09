import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { IssueTemplate } from '../../api/types';
import { baseRoutes, labels, makeIssue, mockApi, states, type Handler } from '../../test/mockApi';
import { renderApp } from '../../test/render';

// LAUN-255 (decisions-T79): the Template chip of the New issue dialog.

const tpl = (id: string, name: string, over: Partial<IssueTemplate> = {}): IssueTemplate => ({
  id,
  teamId: null,
  teamKey: null,
  name,
  title: '',
  description: '',
  priority: null,
  estimate: null,
  assigneeId: null,
  projectId: null,
  stateId: null,
  labelIds: [],
  subTemplateIds: [],
  isDefault: false,
  createdAt: '2026-11-01T00:00:00Z',
  updatedAt: '2026-11-01T00:00:00Z',
  ...over,
});

function setup(templates: IssueTemplate[], extra: Record<string, Handler> = {}) {
  const api = mockApi({
    ...baseRoutes([makeIssue(1)]),
    'GET /api/v1/orgs/:org/issue-templates': () => ({ json: { items: templates } }),
    'POST /api/v1/orgs/:org/issues': (r) => ({
      status: 201,
      json: makeIssue(91, { title: (r.body as { title: string }).title, identifier: 'ORB-91' }),
    }),
    ...extra,
  });
  const creates = () =>
    api.calls.filter((c) => c.method === 'POST' && c.url.pathname === '/api/v1/orgs/orbit/issues');
  return { api, creates };
}

async function openDialog() {
  const user = userEvent.setup();
  renderApp('/orbit/issues');
  await screen.findByText('Issue 1');
  await user.keyboard('c');
  const dialog = await screen.findByRole('dialog', { name: 'New issue' });
  await within(dialog).findByRole('button', { name: /^Status:/ });
  return { user, dialog };
}

beforeEach(() => {
  Object.defineProperty(HTMLElement.prototype, 'offsetParent', {
    configurable: true,
    get() {
      return (this as HTMLElement).parentNode;
    },
  });
});
afterEach(() => {
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  delete (HTMLElement.prototype as { offsetParent?: unknown }).offsetParent;
});

describe('the Template chip (LAUN-255)', () => {
  it('shows no chip when there is no template', async () => {
    setup([]);
    const { dialog } = await openDialog();
    expect(within(dialog).queryByRole('button', { name: /^Template/ })).not.toBeInTheDocument();
  });

  it("starts from the team's default template, and sends the form, not the template id", async () => {
    const bug = tpl('t-bug', 'Bug', {
      teamId: 'team1',
      teamKey: 'ORB',
      isDefault: true,
      description: 'Steps:',
      priority: 2,
      estimate: 3,
      stateId: states[1]!.id,
      labelIds: [labels[0]!.id],
    });
    const { creates } = setup([tpl('t-org', 'Chore', { description: 'chore text' }), bug]);
    const { user, dialog } = await openDialog();
    // The chip, the fields and the other chips show the template.
    await within(dialog).findByRole('button', { name: 'Template: Bug' });
    await waitFor(() =>
      expect(within(dialog).getByRole('textbox', { name: 'Description' })).toHaveValue('Steps:'),
    );
    expect(within(dialog).getByRole('button', { name: 'Priority: High' })).toBeInTheDocument();
    expect(within(dialog).getByRole('button', { name: `Status: ${states[1]!.name}` })).toBeInTheDocument();
    expect(within(dialog).getByRole('button', { name: /^More options/ })).toHaveAccessibleName(/estimate 3/);
    await user.type(within(dialog).getByRole('textbox', { name: 'Title' }), 'Crash');
    await user.click(within(dialog).getByRole('button', { name: 'Create issue' }));
    await waitFor(() => expect(creates()).toHaveLength(1));
    expect(creates()[0]!.body).toMatchObject({
      team: 'ORB',
      title: 'Crash',
      description: 'Steps:',
      priority: 2,
      estimate: 3,
      labels: [labels[0]!.name],
      state: states[1]!.name,
    });
    expect(creates()[0]!.body).not.toHaveProperty('templateId');
  });

  it('is a listbox with the org and team templates; No template clears the fields the template set', async () => {
    const { creates } = setup([
      tpl('t-org', 'Chore', { description: 'chore text', priority: 4 }),
      tpl('t-other', 'Other team', { teamId: 'team2', teamKey: 'WEB' }),
    ]);
    const { user, dialog } = await openDialog();
    const chip = within(dialog).getByRole('button', { name: 'Template' });
    expect(chip).toHaveAttribute('aria-haspopup', 'listbox');
    await user.click(chip);
    const list = screen.getByRole('listbox', { name: 'Template' });
    expect(
      within(list)
        .getAllByRole('option')
        .map((o) => o.textContent),
    ).toEqual(['No template', 'ChoreWhole org']);
    await user.keyboard('{ArrowDown}{Enter}');
    expect(within(dialog).getByRole('button', { name: 'Template: Chore' })).toHaveFocus();
    expect(within(dialog).getByRole('textbox', { name: 'Description' })).toHaveValue('chore text');
    await user.click(within(dialog).getByRole('button', { name: 'Template: Chore' }));
    await user.keyboard('{Enter}'); // No template
    expect(within(dialog).getByRole('textbox', { name: 'Description' })).toHaveValue('');
    await user.type(within(dialog).getByRole('textbox', { name: 'Title' }), 'Plain');
    await user.click(within(dialog).getByRole('button', { name: 'Create issue' }));
    await waitFor(() => expect(creates()).toHaveLength(1));
    expect(creates()[0]!.body).not.toHaveProperty('templateId');
  });

  it('does not start from a default once the person picked No template', async () => {
    setup([tpl('t-bug', 'Bug', { teamKey: 'ORB', teamId: 'team1', isDefault: true, description: 'Steps:' })]);
    const { user, dialog } = await openDialog();
    await within(dialog).findByRole('button', { name: 'Template: Bug' });
    await user.click(within(dialog).getByRole('button', { name: 'Template: Bug' }));
    await user.keyboard('{Enter}');
    expect(within(dialog).getByRole('button', { name: 'Template' })).toBeInTheDocument();
  });

  it('lets the person remove a template default: the request does not bring it back', async () => {
    const { creates } = setup([
      tpl('t-bug', 'Bug', {
        teamKey: 'ORB',
        teamId: 'team1',
        isDefault: true,
        priority: 2,
        description: 'Steps:',
      }),
    ]);
    const { user, dialog } = await openDialog();
    await within(dialog).findByRole('button', { name: 'Priority: High' });
    await user.click(within(dialog).getByRole('button', { name: 'Priority: High' }));
    await user.click(await screen.findByRole('option', { name: /No priority/ }));
    await user.clear(within(dialog).getByRole('textbox', { name: 'Description' }));
    await user.type(within(dialog).getByRole('textbox', { name: 'Title' }), 'Plain');
    await user.click(within(dialog).getByRole('button', { name: 'Create issue' }));
    await waitFor(() => expect(creates()).toHaveLength(1));
    const body = creates()[0]!.body as Record<string, unknown>;
    expect(body).not.toHaveProperty('templateId');
    expect(body.priority).toBe(0);
    expect(body.description).toBeUndefined();
  });

  it("a second template replaces the first one's fields, and keeps what the person typed", async () => {
    const { creates } = setup([
      tpl('t-a', 'Alpha', { description: 'alpha text', priority: 2 }),
      tpl('t-b', 'Beta', { priority: 4 }),
    ]);
    const { user, dialog } = await openDialog();
    const pick = async (name: string) => {
      await user.click(within(dialog).getByRole('button', { name: /^Template/ }));
      await user.click(await screen.findByRole('option', { name: new RegExp(name) }));
    };
    await pick('Alpha');
    expect(within(dialog).getByRole('textbox', { name: 'Description' })).toHaveValue('alpha text');
    await pick('Beta');
    // Alpha's description goes (it was Alpha's); Beta's priority replaces Alpha's.
    expect(within(dialog).getByRole('textbox', { name: 'Description' })).toHaveValue('');
    expect(within(dialog).getByRole('button', { name: 'Priority: Low' })).toBeInTheDocument();
    await user.type(within(dialog).getByRole('textbox', { name: 'Description' }), 'mine');
    await pick('Alpha');
    expect(within(dialog).getByRole('textbox', { name: 'Description' })).toHaveValue('mine');
    await user.type(within(dialog).getByRole('textbox', { name: 'Title' }), 'T');
    await user.click(within(dialog).getByRole('button', { name: 'Create issue' }));
    await waitFor(() => expect(creates()).toHaveLength(1));
    expect(creates()[0]!.body).toMatchObject({ description: 'mine' });
  });

  it("asks the server for the chosen team's templates", async () => {
    const { api } = setup([]);
    await openDialog();
    await waitFor(() =>
      expect(
        api.calls.some(
          (c) => c.url.pathname.endsWith('/issue-templates') && c.url.searchParams.get('team') === 'ORB',
        ),
      ).toBe(true),
    );
  });
});

describe('sub-issue templates and Shift C (LAUN-360)', () => {
  const withSubs = () =>
    tpl('t-feat', 'Feature', {
      teamId: 'team1',
      teamKey: 'ORB',
      isDefault: true,
      subTemplateIds: ['t-a', 't-b'],
    });

  it('offers to create the sub-issues, and names the template in subIssueTemplateId (not templateId)', async () => {
    const { creates } = setup([withSubs()]);
    const { user, dialog } = await openDialog();
    await user.type(within(dialog).getByRole('textbox', { name: 'Title' }), 'Big thing');
    expect(await within(dialog).findByRole('checkbox', { name: 'Also create 2 sub-issues' })).toBeChecked();
    await user.click(within(dialog).getByRole('button', { name: 'Create issue' }));
    await waitFor(() => expect(creates()).toHaveLength(1));
    expect(creates()[0]!.body).toMatchObject({ title: 'Big thing', subIssueTemplateId: 't-feat' });
    expect(creates()[0]!.body).not.toHaveProperty('templateId');
  });

  it('sends no subIssueTemplateId when the box is cleared', async () => {
    const { creates } = setup([withSubs()]);
    const { user, dialog } = await openDialog();
    await user.type(within(dialog).getByRole('textbox', { name: 'Title' }), 'Small thing');
    await user.click(await within(dialog).findByRole('checkbox', { name: 'Also create 2 sub-issues' }));
    await user.click(within(dialog).getByRole('button', { name: 'Create issue' }));
    await waitFor(() => expect(creates()).toHaveLength(1));
    expect(creates()[0]!.body).not.toHaveProperty('subIssueTemplateId');
  });

  it('shows no box for a template without sub-issue templates', async () => {
    setup([tpl('t-x', 'Plain', { teamId: 'team1', teamKey: 'ORB', isDefault: true })]);
    const { dialog } = await openDialog();
    await within(dialog).findByRole('button', { name: 'Template: Plain' });
    expect(within(dialog).queryByRole('checkbox', { name: /sub-issue/ })).not.toBeInTheDocument();
  });

  it('Shift C opens the dialog with the Template picker open and applies no default', async () => {
    setup([
      tpl('t-d', 'Dflt', { teamId: 'team1', teamKey: 'ORB', isDefault: true, description: 'from default' }),
    ]);
    const user = userEvent.setup();
    renderApp('/orbit/issues');
    await screen.findByText('Issue 1');
    await user.keyboard('C');
    const dialog = await screen.findByRole('dialog', { name: 'New issue' });
    const list = await screen.findByRole('listbox', { name: 'Template' });
    expect(within(list).getAllByRole('option').length).toBeGreaterThan(1);
    expect(within(dialog).getByRole('textbox', { name: 'Description' })).toHaveValue('');
    await user.click(within(list).getByRole('option', { name: /Dflt/ }));
    expect(within(dialog).getByRole('textbox', { name: 'Description' })).toHaveValue('from default');
  });

  it('the palette item "New issue from template" opens the dialog on the Template picker', async () => {
    setup([
      tpl('t-d', 'Dflt', { teamId: 'team1', teamKey: 'ORB', isDefault: true, description: 'from default' }),
    ]);
    const user = userEvent.setup();
    renderApp('/orbit/issues');
    await screen.findByText('Issue 1');
    await user.keyboard('{Control>}k{/Control}');
    await screen.findByRole('dialog');
    await user.keyboard('from template');
    await user.click(await screen.findByRole('option', { name: /New issue from template/ }));
    const dialog = await screen.findByRole('dialog', { name: 'New issue' });
    await screen.findByRole('listbox', { name: 'Template' });
    expect(within(dialog).getByRole('textbox', { name: 'Description' })).toHaveValue('');
  });
});
