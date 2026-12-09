import { useMutation, useQueryClient } from '@tanstack/react-query';
import { useOrgSlug } from './org';
import { client, unwrap } from './client';
import { keys } from './keys';
import { uuid } from '../lib/uuid';

/** What a reaction is on (LAUN-260). */
export type ReactionTarget =
  | { kind: 'issue'; identifier: string }
  | { kind: 'comment'; id: string }
  | { kind: 'update'; projectId: string; id: string };

/**
 * Add (add: true) or remove the caller's own emoji reaction. The server answers with the target's groups; the page
 * refetches the lists that hold them (the change feed does the same for another tab or a colleague).
 */
export function useToggleReaction(target: ReactionTarget) {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    mutationFn: ({ emoji, add }: { emoji: string; add: boolean }) => {
      switch (target.kind) {
        case 'issue': {
          const params = { path: { org, issue: target.identifier } };
          return add
            ? unwrap(
                client.POST('/api/v1/orgs/{org}/issues/{issue}/reactions', {
                  params: { ...params, header: { 'Idempotency-Key': uuid() } },
                  body: { emoji },
                }),
              )
            : unwrap(
                client.DELETE('/api/v1/orgs/{org}/issues/{issue}/reactions', {
                  params: { ...params, query: { emoji } },
                }),
              );
        }
        case 'comment': {
          const params = { path: { org, comment: target.id } };
          return add
            ? unwrap(
                client.POST('/api/v1/orgs/{org}/comments/{comment}/reactions', {
                  params: { ...params, header: { 'Idempotency-Key': uuid() } },
                  body: { emoji },
                }),
              )
            : unwrap(
                client.DELETE('/api/v1/orgs/{org}/comments/{comment}/reactions', {
                  params: { ...params, query: { emoji } },
                }),
              );
        }
        case 'update': {
          const params = { path: { org, project: target.projectId, update: target.id } };
          return add
            ? unwrap(
                client.POST('/api/v1/orgs/{org}/projects/{project}/updates/{update}/reactions', {
                  params: { ...params, header: { 'Idempotency-Key': uuid() } },
                  body: { emoji },
                }),
              )
            : unwrap(
                client.DELETE('/api/v1/orgs/{org}/projects/{project}/updates/{update}/reactions', {
                  params: { ...params, query: { emoji } },
                }),
              );
        }
      }
    },
    onSettled: () => {
      if (target.kind === 'issue') void qc.invalidateQueries({ queryKey: keys.issueDetails(org) });
      else if (target.kind === 'comment') void qc.invalidateQueries({ queryKey: keys.commentsAll(org) });
      else void qc.invalidateQueries({ queryKey: keys.projectUpdates(org, target.projectId) });
    },
  });
}
