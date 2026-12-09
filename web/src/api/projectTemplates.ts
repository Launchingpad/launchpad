import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { client, unwrap } from './client';
import { keys } from './keys';
import { useOrgSlug } from './org';
import type { ProjectTemplateInput, UpdateProjectTemplateInput } from './types';

// LAUN-278 (decisions-T98): project templates. Members read; an org admin writes. A template that names a team the
// caller cannot see is not listed, so the picker never shows one it could not use.

/** The org templates first, then each team's, by name. No paging: at most 50 per scope. */
export function useProjectTemplates(enabled = true) {
  const org = useOrgSlug();
  return useQuery({
    queryKey: keys.projectTemplates(org),
    enabled,
    queryFn: () => unwrap(client.GET('/api/v1/orgs/{org}/project-templates', { params: { path: { org } } })),
    select: (r) => r.items,
    staleTime: 60_000,
  });
}

export function useCreateProjectTemplate() {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    mutationFn: (body: ProjectTemplateInput) =>
      unwrap(client.POST('/api/v1/orgs/{org}/project-templates', { params: { path: { org } }, body })),
    onSettled: () => qc.invalidateQueries({ queryKey: keys.projectTemplates(org) }),
  });
}

export function useUpdateProjectTemplate() {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    mutationFn: ({ id, body }: { id: string; body: UpdateProjectTemplateInput }) =>
      unwrap(
        client.PATCH('/api/v1/orgs/{org}/project-templates/{template}', {
          params: { path: { org, template: id } },
          body,
        }),
      ),
    onSettled: () => qc.invalidateQueries({ queryKey: keys.projectTemplates(org) }),
  });
}

export function useDeleteProjectTemplate() {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    mutationFn: (id: string) =>
      unwrap(
        client.DELETE('/api/v1/orgs/{org}/project-templates/{template}', {
          params: { path: { org, template: id } },
        }),
      ),
    onSettled: () => qc.invalidateQueries({ queryKey: keys.projectTemplates(org) }),
  });
}

/** Make a template from a project (LAUN-380, decisions-T142). Admin scope. */
export function useSaveProjectAsTemplate() {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    mutationFn: ({ projectId, name, team }: { projectId: string; name: string; team?: string }) =>
      unwrap(
        client.POST('/api/v1/orgs/{org}/projects/{project}/save-as-template', {
          params: { path: { org, project: projectId } },
          body: { name, ...(team && { team }) },
        }),
      ),
    onSettled: () => qc.invalidateQueries({ queryKey: keys.projectTemplates(org) }),
  });
}
