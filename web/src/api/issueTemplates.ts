import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { client, unwrap } from './client';
import { keys } from './keys';
import { useOrgSlug } from './org';
import type { IssueTemplateInput, UpdateIssueTemplateInput } from './types';

// LAUN-255 (decisions-T79): issue templates. Members read; an org admin writes.

/** The org templates first, then each visible team's (only `team`'s when given), by name. No paging: at most 50 per scope. */
export function useIssueTemplates(enabled = true, team?: string) {
  const org = useOrgSlug();
  return useQuery({
    queryKey: keys.issueTemplates(org, team),
    enabled,
    queryFn: () =>
      unwrap(
        client.GET('/api/v1/orgs/{org}/issue-templates', {
          params: { path: { org }, query: team ? { team } : {} },
        }),
      ),
    select: (r) => r.items,
    staleTime: 60_000,
  });
}

export function useCreateIssueTemplate() {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    mutationFn: (body: IssueTemplateInput) =>
      unwrap(client.POST('/api/v1/orgs/{org}/issue-templates', { params: { path: { org } }, body })),
    onSettled: () => qc.invalidateQueries({ queryKey: keys.issueTemplates(org) }),
  });
}

export function useUpdateIssueTemplate() {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    mutationFn: ({ id, body }: { id: string; body: UpdateIssueTemplateInput }) =>
      unwrap(
        client.PATCH('/api/v1/orgs/{org}/issue-templates/{template}', {
          params: { path: { org, template: id } },
          body,
        }),
      ),
    onSettled: () => qc.invalidateQueries({ queryKey: keys.issueTemplates(org) }),
  });
}

export function useDeleteIssueTemplate() {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    mutationFn: (id: string) =>
      unwrap(
        client.DELETE('/api/v1/orgs/{org}/issue-templates/{template}', {
          params: { path: { org, template: id } },
        }),
      ),
    onSettled: () => qc.invalidateQueries({ queryKey: keys.issueTemplates(org) }),
  });
}
