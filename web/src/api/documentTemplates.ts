import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { client, unwrap } from './client';
import { keys } from './keys';
import { useOrgSlug } from './org';
import type { DocumentTemplateInput, UpdateDocumentTemplateInput } from './types';

// LAUN-383 (decisions-T144): document templates. Members read; an org admin writes.

/** The org templates first, then each visible team's (only `team`'s when given), by name. No paging: at most 50 per scope. */
export function useDocumentTemplates(enabled = true, team?: string) {
  const org = useOrgSlug();
  return useQuery({
    queryKey: keys.documentTemplates(org, team),
    enabled,
    queryFn: () =>
      unwrap(
        client.GET('/api/v1/orgs/{org}/document-templates', {
          params: { path: { org }, query: team ? { team } : {} },
        }),
      ),
    select: (r) => r.items,
    staleTime: 60_000,
  });
}

export function useCreateDocumentTemplate() {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    mutationFn: (body: DocumentTemplateInput) =>
      unwrap(client.POST('/api/v1/orgs/{org}/document-templates', { params: { path: { org } }, body })),
    onSettled: () => qc.invalidateQueries({ queryKey: keys.documentTemplates(org) }),
  });
}

export function useUpdateDocumentTemplate() {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    mutationFn: ({ id, body }: { id: string; body: UpdateDocumentTemplateInput }) =>
      unwrap(
        client.PATCH('/api/v1/orgs/{org}/document-templates/{template}', {
          params: { path: { org, template: id } },
          body,
        }),
      ),
    onSettled: () => qc.invalidateQueries({ queryKey: keys.documentTemplates(org) }),
  });
}

export function useDeleteDocumentTemplate() {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    mutationFn: (id: string) =>
      unwrap(
        client.DELETE('/api/v1/orgs/{org}/document-templates/{template}', {
          params: { path: { org, template: id } },
        }),
      ),
    onSettled: () => qc.invalidateQueries({ queryKey: keys.documentTemplates(org) }),
  });
}
