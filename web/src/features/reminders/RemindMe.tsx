import { useCancelReminder, useReminderOf, useSetReminder, type ReminderTarget } from '../../api/reminders';
import { fullDate } from '../../lib/time';
import { TimeMenu } from '../../ui/TimeMenu';

/**
 * Remind me (LAUN-293, decisions-T86): one reminder per person and item. Pick a time to set or change it; a reminder
 * that is set shows its time, and the menu has Cancel. At the time one inbox row arrives, if the person still sees
 * the item. `id` matches the reminder list; `reference` is what the route takes (an issue identifier or an id).
 */
export function RemindMe({
  type,
  id,
  reference = id,
  className,
}: {
  type: ReminderTarget;
  id: string;
  reference?: string;
  className?: string;
}) {
  const reminder = useReminderOf(type, id);
  const set = useSetReminder(type, reference);
  const cancel = useCancelReminder();
  const label = reminder ? `Reminder: ${fullDate(reminder.remindAt)}` : 'Remind me';
  return (
    <TimeMenu
      label={reminder ? `Change reminder (${fullDate(reminder.remindAt)})` : 'Remind me'}
      dialogTitle="Remind me at"
      maxDays={366}
      trigger={label}
      triggerClassName={className}
      hideChevron
      onPick={(iso) => set.mutate(iso)}
      extra={
        reminder
          ? [{ label: 'Cancel reminder', danger: true, onSelect: () => cancel.mutate(reminder.id) }]
          : undefined
      }
    />
  );
}
