import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it } from 'vitest';
import type { Product, Team } from '../../api/types';
import { baseRoutes, mockApi, team as orb } from '../../test/mockApi';
import { renderApp } from '../../test/render';

// LAUN-327: Settings, Teams groups the table by product like the sidebar (T18 #7, #8).
const mkTeam = (key: string, over: Partial<Team> = {}): Team => ({
  ...orb,
  id: `t-${key}`,
  key,
  name: `Team ${key}`,
  productIds: [],
  ...over,
});
const mkProduct = (slug: string, over: Partial<Product> = {}): Product => ({
  id: `p-${slug}`,
  slug,
  name: slug[0]!.toUpperCase() + slug.slice(1),
  description: '',
  icon: null,
  color: null,
  version: 1,
  teamKeys: [],
  createdAt: '2026-10-01T00:00:00Z',
  updatedAt: '2026-10-01T00:00:00Z',
  archivedAt: null,
  ...over,
});
const page = <T,>(items: T[]) => ({ items, nextCursor: null });

/** `hold` keeps the products read pending until `release()`; `settled()` says the read has been answered. */
function serve(teams: Team[], products: Product[] | 'fail', hold = false) {
  let release: () => void = () => {};
  const gate = hold ? new Promise<void>((r) => (release = r)) : Promise.resolve();
  let answered = false;
  const patches: unknown[] = [];
  mockApi({
    ...baseRoutes(),
    'GET /api/v1/orgs/:org/teams': () => ({ json: page(teams) }),
    'GET /api/v1/orgs/:org/products': async () => {
      await gate;
      answered = true;
      return products === 'fail'
        ? { status: 500, json: { error: 'boom', code: 'internal' } }
        : { json: page(products) };
    },
    'PATCH /api/v1/orgs/:org/teams/:team': (r) => {
      patches.push({ team: r.params.team, body: r.body });
      return { json: { ...teams.find((t) => t.key === r.params.team)!, ...(r.body as object) } };
    },
  });
  return { release, settled: () => answered, patches };
}

const table = async () => screen.findByRole('table', { name: 'Teams' });
const headers = (t: HTMLElement) =>
  within(t)
    .queryAllByRole('columnheader')
    .filter((h) => h.getAttribute('scope') === 'colgroup')
    .map((h) => h.textContent);

describe('Settings, Teams grouped by product', () => {
  it('shows a header per product with its count, then Other teams', async () => {
    serve(
      [mkTeam('ALP', { productIds: ['p-web'] }), mkTeam('BET', { productIds: ['p-web'] }), mkTeam('GAM')],
      [mkProduct('web')],
    );
    renderApp('/orbit/settings/teams');
    const t = await table();
    await within(t).findByText('Web');
    expect(headers(t)).toEqual(['Web 2 teams', 'Other teams 1 team']);
    const rows = within(t)
      .getAllByRole('row')
      .map((r) => r.textContent ?? '');
    expect(rows.findIndex((r) => r.includes('GAM'))).toBeGreaterThan(
      rows.findIndex((r) => r.includes('BET')),
    );
  });

  it('is the flat table with no products, a failed read, or only archived products', async () => {
    for (const products of [
      [],
      'fail',
      [mkProduct('old', { archivedAt: '2026-10-02T00:00:00Z' })],
    ] as const) {
      const api = serve(
        [mkTeam('ALP', { productIds: ['p-old'] }), mkTeam('BET')],
        products as Product[] | 'fail',
      );
      const { unmount } = renderApp('/orbit/settings/teams');
      await waitFor(() => expect(api.settled()).toBe(true));
      const t = await table();
      await within(t).findByText('ALP');
      expect(headers(t)).toEqual([]);
      unmount();
    }
  });

  it('lists a team in two products under each, and the actions work on either row', async () => {
    serve([mkTeam('ALP', { productIds: ['p-web', 'p-api'] })], [mkProduct('web'), mkProduct('api')]);
    const user = userEvent.setup();
    renderApp('/orbit/settings/teams');
    const t = await table();
    await within(t).findAllByText('ALP');
    expect(headers(t)).toEqual(['Web 1 team', 'Api 1 team']);
    const renames = within(t).getAllByRole('button', { name: 'Rename team ALP' });
    expect(renames).toHaveLength(2);
    expect(within(t).getAllByRole('button', { name: 'Delete team ALP' })).toHaveLength(2);
    await user.click(renames[1]!);
    expect(await screen.findByRole('dialog')).toBeInTheDocument();
  });

  it('shows no flat table while the products read is pending', async () => {
    const api = serve([mkTeam('ALP', { productIds: ['p-web'] })], [mkProduct('web')], true);
    renderApp('/orbit/settings/teams');
    await screen.findByRole('heading', { name: 'Teams' });
    expect(screen.queryByRole('table', { name: 'Teams' })).not.toBeInTheDocument();
    api.release();
    const t = await table();
    await within(t).findByText('Web');
    expect(headers(t)).toEqual(['Web 1 team']);
  });

  it('turns cycles off from either row of a team in two products', async () => {
    const api = serve(
      [mkTeam('ALP', { productIds: ['p-web', 'p-api'], cyclesEnabled: true })],
      [mkProduct('web'), mkProduct('api')],
    );
    const user = userEvent.setup();
    renderApp('/orbit/settings/teams');
    const t = await table();
    const switches = await within(t).findAllByRole('switch', { name: 'Cycles for ALP' });
    expect(switches).toHaveLength(2);
    await user.click(switches[1]!);
    await waitFor(() => expect(api.patches).toHaveLength(1));
    await user.click(within(await table()).getAllByRole('switch', { name: 'Cycles for ALP' })[0]!);
    await waitFor(() => expect(api.patches).toHaveLength(2));
    expect(api.patches[0]).toEqual({ team: 'ALP', body: { cyclesEnabled: false } });
  });
});
