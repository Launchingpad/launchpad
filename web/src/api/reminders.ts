import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { client, unwrap } from './client';
import { ApiError, errorMessage } from './errors';
import { keys } from './keys';
import { useOrgSlug } from './org';
import type { Reminder } from './types';
import { useToast } from '../ui/Toast';
import { uuid } from '../lib/uuid';

// Reminders of the signed-in person on an issue, a project or a document (LAUN-293, decisions-T86 #7-#10).

export type ReminderTarget = Reminder['targetType'];

/** The caller's pending reminders (at most 200; the list has no cursor). */
export function useReminders() {
  const org = useOrgSlug();
  return useQuery({
    queryKey: keys.reminders(org),
    queryFn: () => unwrap(client.GET('/api/v1/orgs/{org}/reminders', { params: { path: { org } } })),
    staleTime: 30_000,
  });
}

/** The caller's reminder on one item, or undefined. */
export function useReminderOf(type: ReminderTarget, id: string | undefined): Reminder | undefined {
  const q = useReminders();
  return id ? q.data?.items.find((r) => r.targetType === type && r.targetId === id) : undefined;
}

/**
 * Set or change the reminder on an item. `ref` is the issue identifier, the project id or the document id.
 * A reminder fires once; the inbox gets one row at the time.
 */
export function useSetReminder(type: ReminderTarget, ref: string) {
  const qc = useQueryClient();
  const org = useOrgSlug();
  const toast = useToast();
  return useMutation({
    mutationFn: (remindAt: string) => {
      const header = { 'Idempotency-Key': uuid() };
      const body = { remindAt };
      switch (type) {
        case 'issue':
          return unwrap(
            client.PUT('/api/v1/orgs/{org}/issues/{issue}/reminder', {
              params: { path: { org, issue: ref }, header },
              body,
            }),
          );
        case 'project':
          return unwrap(
            client.PUT('/api/v1/orgs/{org}/projects/{project}/reminder', {
              params: { path: { org, project: ref }, header },
              body,
            }),
          );
        default:
          return unwrap(
            client.PUT('/api/v1/orgs/{org}/documents/{document}/reminder', {
              params: { path: { org, document: ref }, header },
              body,
            }),
          );
      }
    },
    onSuccess: () => toast.show('Reminder set'),
    onError: (err) =>
      toast.show(isReminderCap(err) ? 'You have 200 reminders; cancel one first.' : errorMessage(err), {
        kind: 'error',
      }),
    onSettled: () => void qc.invalidateQueries({ queryKey: keys.reminders(org) }),
  });
}

/** The server's 400 for the 200-reminder cap (decisions-T86 #8): "at most 200 pending reminders". */
function isReminderCap(err: unknown): boolean {
  return err instanceof ApiError && err.status === 400 && /pending reminders/.test(err.message);
}

/** Cancel one reminder by its id. */
export function useCancelReminder() {
  const qc = useQueryClient();
  const org = useOrgSlug();
  const toast = useToast();
  return useMutation({
    mutationFn: (id: string) =>
      unwrap(
        client.DELETE('/api/v1/orgs/{org}/reminders/{reminder}', { params: { path: { org, reminder: id } } }),
      ),
    onSuccess: () => toast.show('Reminder cancelled'),
    onError: (err) => toast.show(errorMessage(err), { kind: 'error' }),
    onSettled: () => void qc.invalidateQueries({ queryKey: keys.reminders(org) }),
  });
}
