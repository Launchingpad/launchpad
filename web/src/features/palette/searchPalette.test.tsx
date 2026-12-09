import { fireEvent, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { baseRoutes, makeIssue, mockApi, searchHit } from '../../test/mockApi';
import { renderApp } from '../../test/render';

// LAUN-371 (decisions-T123): the Cmd+K palette on GET /search, the recents, and Cmd+F on a list.
const issue = makeIssue(5, { title: 'Deploy fails on Tuesday' });
const project = {
  type: 'project' as const,
  id: '0190aaaa-0000-7000-8000-000000000001',
  identifier: null,
  slug: null,
  title: 'Deploy plan',
  state: 'started',
  stateType: null,
  teamKey: null,
  archived: false,
  matchedIn: 'title' as const,
  snippet: [],
  createdAt: '2026-01-01T00:00:00Z',
  updatedAt: '2026-01-01T00:00:00Z',
};

function setup(over: Parameters<typeof mockApi>[0] = {}) {
  return mockApi({
    ...baseRoutes([makeIssue(1)]),
    'GET /api/v1/orgs/:org/search': () => ({
      json: {
        items: [
          searchHit(issue, [
            { text: 'the ', match: false },
            { text: 'deploy', match: true },
            { text: ' step <b>broke</b>', match: false },
          ]),
          project,
        ],
        nextCursor: null,
      },
    }),
    ...over,
  });
}

async function open(path = '/orbit/issues') {
  const user = userEvent.setup();
  renderApp(path);
  await screen.findByText('Issue 1');
  await user.keyboard('{Meta>}k{/Meta}');
  const box = await screen.findByRole('combobox', { name: 'Search issues and commands' });
  return { user, box };
}

describe('palette search (LAUN-371)', () => {
  it('lists issues and projects, the snippet as text with marks and no markup', async () => {
    const api = setup();
    const { user, box } = await open();
    await user.type(box, 'deploy');
    const opt = await screen.findByRole('option', { name: /ORB-5/ });
    const mark = opt.querySelector('mark');
    expect(mark).toHaveTextContent('deploy');
    // Stored markup is data: it shows as text and makes no element.
    expect(opt).toHaveTextContent('step <b>broke</b>');
    expect(opt.querySelector('b')).toBeNull();
    expect(screen.getByRole('option', { name: /Deploy plan/ })).toBeInTheDocument();
    const call = api.calls.find((c) => c.url.pathname.endsWith('/search'))!;
    expect(call.url.searchParams.get('type')).toBe('issue,project');
    expect(await screen.findByText('2 results')).toBeInTheDocument();
  });

  it('choosing a result remembers the search and the issue, then opens it', async () => {
    const api = setup();
    const { user, box } = await open();
    await user.type(box, 'deploy');
    await user.click(await screen.findByRole('option', { name: /ORB-5/ }));
    await waitFor(() =>
      expect(
        api.calls
          .filter((c) => c.method === 'POST' && c.url.pathname.endsWith('/me/search-recents'))
          .map((c) => c.body),
      ).toEqual([
        { kind: 'query', query: 'deploy' },
        { kind: 'issue', issueId: issue.id },
      ]),
    );
  });

  it('a project result goes to the project page', async () => {
    setup({
      'GET /api/v1/orgs/:org/projects/:project': () => ({
        status: 404,
        json: { error: 'x', code: 'not_found' },
      }),
    });
    const { user, box } = await open();
    await user.type(box, 'deploy');
    await user.click(await screen.findByRole('option', { name: /Deploy plan/ }));
    expect(await screen.findByText('Project not found')).toBeInTheDocument();
  });

  it('a failed search says so', async () => {
    setup({
      'GET /api/v1/orgs/:org/search': () => ({ status: 503, json: { error: 'busy', code: 'overloaded' } }),
    });
    const { user, box } = await open();
    await user.type(box, 'deploy');
    expect(await screen.findByText(/Search failed/)).toBeInTheDocument();
  });

  it('with nothing typed it shows recent issues and searches; a recent search fills the box; Clear forgets', async () => {
    const api = setup({
      'GET /api/v1/orgs/:org/me/search-recents': () => ({
        json: {
          queries: [{ query: 'flaky tests', usedAt: '2026-11-01T10:00:00Z' }],
          issues: [
            {
              id: issue.id,
              identifier: 'ORB-5',
              title: 'Deploy fails on Tuesday',
              state: 'Todo',
              stateType: 'unstarted',
              stateColor: '#999999',
              teamKey: 'ORB',
              usedAt: '2026-11-01T10:00:00Z',
            },
          ],
        },
      }),
      'DELETE /api/v1/orgs/:org/me/search-recents': () => ({ status: 204 }),
    });
    const { user, box } = await open();
    expect(await screen.findByText('Recent issues')).toBeInTheDocument();
    expect(screen.getByRole('option', { name: /ORB-5/ })).toBeInTheDocument();
    await user.click(screen.getByRole('option', { name: 'flaky tests' }));
    expect(box).toHaveValue('flaky tests');
    await user.clear(box);
    await user.click(await screen.findByRole('option', { name: 'Clear recent searches and issues' }));
    await waitFor(() => expect(api.calls.some((c) => c.method === 'DELETE')).toBe(true));
  });

  it('an agent-style 403 on the recents leaves the palette working', async () => {
    setup({
      'GET /api/v1/orgs/:org/me/search-recents': () => ({
        status: 403,
        json: { error: 'no', code: 'forbidden' },
      }),
    });
    const { box } = await open();
    expect(screen.getByRole('option', { name: /Create issue/ })).toBeInTheDocument();
    expect(screen.queryByText('Recent issues')).toBeNull();
    expect(box).toBeInTheDocument();
  });
});

describe('palette details (LAUN-371 review)', () => {
  it('keeps the previous rows while the next text is fetched', async () => {
    let release: (() => void) | undefined;
    setup({
      'GET /api/v1/orgs/:org/search': async (r) => {
        if (r.url.searchParams.get('q') === 'deploy x') await new Promise<void>((res) => (release = res));
        return { json: { items: [searchHit(issue)], nextCursor: null } };
      },
    });
    const { user, box } = await open();
    await user.type(box, 'deploy');
    await screen.findByRole('option', { name: /ORB-5/ });
    await user.type(box, ' x');
    await waitFor(() => expect(release).toBeDefined());
    expect(screen.getByRole('option', { name: /ORB-5/ })).toBeInTheDocument();
    release?.();
    await screen.findByText('1 results');
  });

  it('says Searching while the typed text has not settled and nothing is listed yet', async () => {
    setup({ 'GET /api/v1/orgs/:org/search': () => ({ json: { items: [], nextCursor: null } }) });
    const { user, box } = await open();
    await user.type(box, 'zzzz');
    expect(screen.getByText(/Searching…/)).toBeInTheDocument();
    expect(await screen.findByText(/No results/)).toBeInTheDocument();
  });

  it('with only recent issues, Clear sits under its own header, not under Recent searches', async () => {
    setup({
      'GET /api/v1/orgs/:org/me/search-recents': () => ({
        json: {
          queries: [],
          issues: [
            {
              id: issue.id,
              identifier: 'ORB-5',
              title: 'Deploy fails on Tuesday',
              state: 'Todo',
              stateType: 'unstarted',
              stateColor: '#999999',
              teamKey: 'ORB',
              usedAt: '2026-11-01T10:00:00Z',
            },
          ],
        },
      }),
    });
    await open();
    expect(await screen.findByText('Recent issues')).toBeInTheDocument();
    expect(screen.queryByText('Recent searches')).toBeNull();
    expect(screen.getByText('Clear recents')).toBeInTheDocument();
  });
});

function press(init: KeyboardEventInit, target: EventTarget = document) {
  const e = new KeyboardEvent('keydown', { key: 'f', bubbles: true, cancelable: true, ...init });
  target.dispatchEvent(e);
  return e;
}

describe('Cmd+F on a list (LAUN-371)', () => {
  afterEach(() => vi.restoreAllMocks());

  it('Ctrl+F (not a Mac) focuses the list search box; a second press is left to the browser', async () => {
    setup();
    renderApp('/orbit/issues');
    await screen.findByText('Issue 1');
    const box = screen.getByRole('searchbox', { name: /Search issues/ });
    expect(press({ metaKey: true }).defaultPrevented).toBe(false); // Meta is not the key here
    const first = press({ ctrlKey: true });
    expect(first.defaultPrevented).toBe(true);
    expect(box).toHaveFocus();
    expect(press({ ctrlKey: true }, box).defaultPrevented).toBe(false);
  });

  it('on a Mac only Cmd+F works; Ctrl+F stays cursor-forward', async () => {
    vi.spyOn(navigator, 'platform', 'get').mockReturnValue('MacIntel');
    setup();
    renderApp('/orbit/issues');
    await screen.findByText('Issue 1');
    expect(press({ ctrlKey: true }).defaultPrevented).toBe(false);
    const e = press({ metaKey: true });
    expect(e.defaultPrevented).toBe(true);
    expect(screen.getByRole('searchbox', { name: /Search issues/ })).toHaveFocus();
  });

  it('another text field keeps its key', async () => {
    setup();
    renderApp('/orbit/issues');
    await screen.findByText('Issue 1');
    const other = document.createElement('input');
    document.body.appendChild(other);
    other.focus();
    expect(press({ ctrlKey: true }, other).defaultPrevented).toBe(false);
    other.remove();
  });

  it('is left alone while the palette is open', async () => {
    setup();
    await open();
    expect(press({ ctrlKey: true }).defaultPrevented).toBe(false);
    expect(within(screen.getByRole('dialog')).getByRole('combobox')).toBeInTheDocument();
    fireEvent.keyDown(document, { key: 'Escape' });
  });
});
