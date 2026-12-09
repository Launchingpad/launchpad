import { describe, expect, it, vi } from 'vitest';
import { render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { AdvancedFilterDialog } from './AdvancedFilterDialog';

describe('AdvancedFilterDialog', () => {
  it('builds a nested filter and applies it', async () => {
    const user = userEvent.setup();
    const onApply = vi.fn();
    render(<AdvancedFilterDialog value={undefined} onApply={onApply} onClose={() => {}} />);
    await user.click(screen.getByRole('button', { name: 'Add rule' }));
    await user.selectOptions(screen.getByLabelText('Field 1.1'), 'priority');
    await user.type(screen.getByLabelText('Value 1.1'), '1, 2');
    await user.click(screen.getByRole('button', { name: 'Add group' }));
    const nested = screen.getByRole('group', { name: 'Group 1.2' });
    await user.selectOptions(within(nested).getByLabelText('Field 1.2.1'), 'blocked');
    await user.click(screen.getByRole('button', { name: 'Apply' }));
    expect(onApply).toHaveBeenCalledWith({
      and: [
        { field: 'priority', op: 'in', value: [1, 2] },
        { field: 'blocked', op: 'is', value: true },
      ],
    });
  });
  it('shows the current filter and clears it', async () => {
    const user = userEvent.setup();
    const onApply = vi.fn();
    const onClose = vi.fn();
    render(
      <AdvancedFilterDialog
        value={{
          or: [
            { field: 'assignee', op: 'in', value: ['me'] },
            { field: 'blocked', op: 'is', value: true },
          ],
        }}
        onApply={onApply}
        onClose={onClose}
      />,
    );
    expect(screen.getByLabelText('Match 1')).toHaveValue('or');
    await user.click(screen.getByRole('button', { name: 'Clear' }));
    expect(onApply).toHaveBeenCalledWith(undefined);
    expect(onClose).toHaveBeenCalled();
  });
  it('refuses a filter the server would refuse, and says why', async () => {
    const user = userEvent.setup();
    const onApply = vi.fn();
    // Three levels of "None of" are six levels for the server.
    const rule = { field: 'blocked', op: 'is', value: true };
    const deep = {
      not: {
        or: [{ not: { or: [rule, { not: { or: [rule, { field: 'duplicate', op: 'is', value: true }] } }] } }],
      },
    };
    render(<AdvancedFilterDialog value={deep} onApply={onApply} onClose={() => {}} />);
    expect(screen.getByRole('alert')).toHaveTextContent(/nested deeper/);
    expect(screen.getByRole('button', { name: 'Apply' })).toBeDisabled();
    await user.click(screen.getByRole('button', { name: 'Apply' }));
    expect(onApply).not.toHaveBeenCalled();
  });
  it('lists the rules it leaves out', async () => {
    const user = userEvent.setup();
    render(<AdvancedFilterDialog value={undefined} onApply={() => {}} onClose={() => {}} />);
    await user.click(screen.getByRole('button', { name: 'Add rule' }));
    expect(screen.getByRole('status')).toHaveTextContent(/Left out, no value: Assignee is either of/);
  });
  // LAUN-361: a field with a list of choices gets a picker in place of comma text.
  it('picks values from a list', async () => {
    const user = userEvent.setup();
    const onApply = vi.fn();
    render(
      <AdvancedFilterDialog
        value={undefined}
        options={{
          assignee: [
            { id: 'me', label: 'Me' },
            { id: 'ada', label: 'Ada Lovelace' },
          ],
          priority: [
            { id: '1', label: 'Urgent' },
            { id: '2', label: 'High' },
          ],
        }}
        onApply={onApply}
        onClose={() => {}}
      />,
    );
    await user.click(screen.getByRole('button', { name: 'Add rule' }));
    await user.selectOptions(screen.getByLabelText('Add value 1.1'), 'ada');
    await user.selectOptions(screen.getByLabelText('Add value 1.1'), 'me');
    expect(screen.getByLabelText('Add value 1.1')).toBeDisabled();
    await user.click(screen.getByRole('button', { name: 'Remove Me from 1.1' }));
    await user.click(screen.getByRole('button', { name: 'Apply' }));
    expect(onApply).toHaveBeenCalledWith({ field: 'assignee', op: 'in', value: ['ada'] });
    // A numeric field keeps numbers.
    await user.selectOptions(screen.getByLabelText('Field 1.1'), 'priority');
    await user.selectOptions(screen.getByLabelText('Add value 1.1'), '2');
    await user.click(screen.getByRole('button', { name: 'Apply' }));
    expect(onApply).toHaveBeenLastCalledWith({ field: 'priority', op: 'in', value: [2] });
  });
  it('offers the link, file and added-to-cycle rules', async () => {
    const user = userEvent.setup();
    const onApply = vi.fn();
    render(<AdvancedFilterDialog value={undefined} onApply={onApply} onClose={() => {}} />);
    await user.click(screen.getByRole('button', { name: 'Add rule' }));
    await user.selectOptions(screen.getByLabelText('Field 1.1'), 'hasLink');
    await user.click(screen.getByRole('button', { name: 'Add rule' }));
    await user.selectOptions(screen.getByLabelText('Field 1.2'), 'addedToCycleAt');
    await user.selectOptions(screen.getByLabelText('Operator 1.2'), 'set');
    await user.click(screen.getByRole('button', { name: 'Apply' }));
    expect(onApply).toHaveBeenCalledWith({
      and: [
        { field: 'hasLink', op: 'is', value: true },
        { field: 'addedToCycleAt', op: 'set' },
      ],
    });
  });
  it('keeps a value that holds a comma as one value', async () => {
    const user = userEvent.setup();
    const onApply = vi.fn();
    render(
      <AdvancedFilterDialog
        value={{ field: 'label', op: 'any', value: ['a, b'] }}
        options={{
          label: [
            { id: 'a, b', label: 'a, b' },
            { id: 'c', label: 'c' },
          ],
        }}
        onApply={onApply}
        onClose={() => {}}
      />,
    );
    expect(screen.getAllByRole('button', { name: /^Remove .* from 1\.1$/ })).toHaveLength(1);
    await user.selectOptions(screen.getByLabelText('Add value 1.1'), 'c');
    await user.click(screen.getByRole('button', { name: 'Apply' }));
    expect(onApply).toHaveBeenCalledWith({ field: 'label', op: 'any', value: ['a, b', 'c'] });
  });
  it('shows the raw id of a value the list does not hold, and removes it', async () => {
    const user = userEvent.setup();
    render(
      <AdvancedFilterDialog
        value={{ field: 'project', op: 'in', value: ['gone-id'] }}
        options={{ project: [{ id: 'p1', label: 'Web' }] }}
        onApply={() => {}}
        onClose={() => {}}
      />,
    );
    expect(screen.getByText('gone-id')).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'Remove gone-id from 1.1' }));
    expect(screen.queryByText('gone-id')).toBeNull();
    expect(screen.getAllByRole('status').some((x) => x.textContent === 'Removed gone-id')).toBe(true);
  });
  it('moves focus to the add list after a removal and says what changed', async () => {
    const user = userEvent.setup();
    render(
      <AdvancedFilterDialog
        value={{ field: 'assignee', op: 'in', value: ['me'] }}
        options={{ assignee: [{ id: 'me', label: 'Me' }] }}
        onApply={() => {}}
        onClose={() => {}}
      />,
    );
    await user.click(screen.getByRole('button', { name: 'Remove Me from 1.1' }));
    await vi.waitFor(() => expect(screen.getByLabelText('Add value 1.1')).toHaveFocus());
    expect(screen.getAllByRole('status').some((s) => s.textContent === 'Removed Me')).toBe(true);
  });
  it('falls back to the text box when a field has an empty list and nothing is chosen', async () => {
    const user = userEvent.setup();
    render(
      <AdvancedFilterDialog
        value={undefined}
        options={{ assignee: [] }}
        onApply={() => {}}
        onClose={() => {}}
      />,
    );
    await user.click(screen.getByRole('button', { name: 'Add rule' }));
    expect(screen.getByLabelText('Value 1.1')).toBeInstanceOf(HTMLInputElement);
  });
});
