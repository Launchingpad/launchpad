import { screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it } from 'vitest';
import { baseRoutes, mockApi, team } from '../../test/mockApi';
import { renderApp } from '../../test/render';

// LAUN-307: an admin picks the unit of the cycle graph for a team with cycles on.
describe('cycle graph unit', () => {
  it('shows a labelled select with help and sends cycleMeasure', async () => {
    let sent: unknown = null;
    mockApi({
      ...baseRoutes(),
      'GET /api/v1/orgs/:org/teams': () => ({
        json: { items: [{ ...team, cyclesEnabled: true }], nextCursor: null },
      }),
      'PATCH /api/v1/orgs/:org/teams/:team': (r) => {
        sent = r.body;
        return { json: { ...team, cyclesEnabled: true, ...(r.body as object) } };
      },
    });
    renderApp('/orbit/settings/teams');
    const select = await screen.findByLabelText('Cycle graph unit for ORB');
    expect(screen.getByText(/fall back to issues/)).toBeInTheDocument();
    await userEvent.setup().selectOptions(select, 'points');
    expect(sent).toEqual({ cycleMeasure: 'points' });
  });

  // LAUN-363: the planning settings send only the field that changed.
  it('sends the default estimate, the late grace and the weekend days', async () => {
    const sent: unknown[] = [];
    mockApi({
      ...baseRoutes(),
      'GET /api/v1/orgs/:org/teams': () => ({
        json: { items: [{ ...team, cyclesEnabled: true }], nextCursor: null },
      }),
      'PATCH /api/v1/orgs/:org/teams/:team': (r) => {
        sent.push(r.body);
        return { json: { ...team, cyclesEnabled: true, ...(r.body as object) } };
      },
    });
    renderApp('/orbit/settings/teams');
    const user = userEvent.setup();
    await user.selectOptions(await screen.findByLabelText('Default estimate for ORB'), '3');
    await user.selectOptions(screen.getByLabelText('Late completions for ORB'), '12');
    await user.click(screen.getByLabelText('Friday is a weekend day for ORB'));
    expect(sent).toEqual([{ defaultEstimate: 3 }, { cycleLateHours: 12 }, { cycleWeekendDays: [0, 5, 6] }]);
  });

  it('keeps one working day: the seventh weekend box cannot be ticked', async () => {
    mockApi({
      ...baseRoutes(),
      'GET /api/v1/orgs/:org/teams': () => ({
        json: {
          items: [{ ...team, cyclesEnabled: true, cycleWeekendDays: [0, 1, 2, 3, 4, 6] }],
          nextCursor: null,
        },
      }),
    });
    renderApp('/orbit/settings/teams');
    expect(await screen.findByRole('group', { name: 'Weekend days for ORB' })).toBeInTheDocument();
    expect(screen.getByLabelText('Friday is a weekend day for ORB')).toBeDisabled();
    expect(screen.getByLabelText('Monday is a weekend day for ORB')).toBeEnabled();
  });
});
