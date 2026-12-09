import { useMutation, useQuery, useQueryClient, type QueryClient } from '@tanstack/react-query';
import { client, unwrap } from '../../api/client';
import { keys } from '../../api/keys';
import { useOrgSlug } from '../../api/org';
import type { CreateProjectInput, Project, UpdateProjectInput } from '../../api/types';
import type { components } from '../../api/schema';

export type Milestone = components['schemas']['Milestone'];
export type ProjectGraphData = components['schemas']['ProjectGraph'];
export type ProjectUpdate = components['schemas']['ProjectUpdate'];
export type ProjectUpdateHealth = components['schemas']['ProjectUpdateHealth'];

const MAX_PAGES = 20;

/** Every project of the org that is not archived (the list page and the sidebar need no other call). */
export function useAllProjects(enabled = true) {
  const org = useOrgSlug();
  return useQuery({
    queryKey: keys.projectsAll(org),
    enabled,
    queryFn: async () => {
      const items: Project[] = [];
      let cursor: string | undefined;
      for (let i = 0; i < MAX_PAGES; i++) {
        const r = await unwrap(
          client.GET('/api/v1/orgs/{org}/projects', {
            params: { path: { org }, query: { limit: 50, cursor } },
          }),
        );
        items.push(...r.items);
        if (!r.nextCursor) break;
        cursor = r.nextCursor;
      }
      return items;
    },
    staleTime: 30_000,
  });
}

export function useMilestones(projectId: string, enabled = true) {
  const org = useOrgSlug();
  return useQuery({
    queryKey: keys.milestones(org, projectId),
    enabled: enabled && !!projectId,
    queryFn: async () => {
      const items: Milestone[] = [];
      let cursor: string | undefined;
      for (let i = 0; i < MAX_PAGES; i++) {
        const r = await unwrap(
          client.GET('/api/v1/orgs/{org}/milestones', {
            params: { path: { org }, query: { project: projectId, limit: 50, cursor } },
          }),
        );
        items.push(...r.items);
        if (!r.nextCursor) break;
        cursor = r.nextCursor;
      }
      return items;
    },
    staleTime: 30_000,
  });
}

/** Every live milestone of the org, in one read (LAUN-301: the timeline draws them). The server hides those of hidden projects. */
export function useAllMilestones(enabled: boolean) {
  const org = useOrgSlug();
  return useQuery({
    queryKey: keys.milestonesAll(org),
    enabled,
    queryFn: async () => {
      const items: Milestone[] = [];
      let cursor: string | undefined;
      for (let i = 0; i < MAX_PAGES; i++) {
        const r = await unwrap(
          client.GET('/api/v1/orgs/{org}/milestones', {
            params: { path: { org }, query: { limit: 50, cursor } },
          }),
        );
        items.push(...r.items);
        if (!r.nextCursor) break;
        cursor = r.nextCursor;
      }
      return items;
    },
    staleTime: 30_000,
  });
}

/** Add a milestone to a project (LAUN-177: the New project dialog makes them right after the project). */
export function useCreateMilestone() {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    mutationFn: (body: components['schemas']['CreateMilestoneInput']) =>
      unwrap(client.POST('/api/v1/orgs/{org}/milestones', { params: { path: { org } }, body })),
    onSuccess: (_m, body) => void qc.invalidateQueries({ queryKey: keys.milestones(org, body.projectId) }),
  });
}

function refreshMilestones(qc: QueryClient, org: string) {
  void qc.invalidateQueries({ queryKey: ['org', org, 'milestones'] });
}

/** Rename, re-date or move a milestone in the list (LAUN-279). PATCH sortOrder is the reorder. */
export function useUpdateMilestone() {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    mutationFn: (v: { id: string; body: components['schemas']['UpdateMilestoneInput'] }) =>
      unwrap(
        client.PATCH('/api/v1/orgs/{org}/milestones/{milestone}', {
          params: { path: { org, milestone: v.id } },
          body: v.body,
        }),
      ),
    onSuccess: (saved: Milestone) => writeMilestone(qc, org, saved),
    onSettled: () => refreshMilestones(qc, org),
  });
}

/** Put a saved milestone into every milestone list (LAUN-370), so a marker keeps its date before any refetch. */
function writeMilestone(qc: QueryClient, org: string, saved: Milestone) {
  qc.setQueriesData<Milestone[]>({ queryKey: ['org', org, 'milestones'] }, (old) =>
    Array.isArray(old) ? old.map((m) => (m.id === saved.id ? { ...m, ...saved } : m)) : old,
  );
}

/** Save a new order: one PATCH for each milestone whose sort order changed. */
export function useReorderMilestones(projectId: string) {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    mutationFn: async (plan: { id: string; sortOrder: number }[]) => {
      for (const p of plan) {
        await unwrap(
          client.PATCH('/api/v1/orgs/{org}/milestones/{milestone}', {
            params: { path: { org, milestone: p.id } },
            body: { sortOrder: p.sortOrder },
          }),
        );
      }
    },
    // The list shows the new order at once; the refetch after the writes puts the server's order back on an error.
    onMutate: (plan) => {
      qc.setQueryData<Milestone[]>(keys.milestones(org, projectId), (old) =>
        old?.map((m) => {
          const hit = plan.find((x) => x.id === m.id);
          return hit ? { ...m, sortOrder: hit.sortOrder } : m;
        }),
      );
    },
    onSettled: () => refreshMilestones(qc, org),
  });
}

/** Delete a milestone (LAUN-279). Its issues keep the project and lose the milestone. */
export function useDeleteMilestone() {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    mutationFn: (id: string) =>
      unwrap(
        client.DELETE('/api/v1/orgs/{org}/milestones/{milestone}', {
          params: { path: { org, milestone: id } },
        }),
      ),
    onSettled: () => {
      refreshMilestones(qc, org);
      refreshProjects(qc, org);
      void qc.invalidateQueries({ queryKey: keys.issues(org) });
      void qc.invalidateQueries({ queryKey: keys.issueDetails(org) });
    },
  });
}

/** Make a project from a milestone (LAUN-279). The issues move to the new project. */
export function useConvertMilestone() {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    mutationFn: (id: string) =>
      unwrap(
        client.POST('/api/v1/orgs/{org}/milestones/{milestone}/convert', {
          params: { path: { org, milestone: id } },
        }),
      ),
    onSettled: () => {
      refreshMilestones(qc, org);
      refreshProjects(qc, org);
      void qc.invalidateQueries({ queryKey: keys.projectDetails(org) });
      void qc.invalidateQueries({ queryKey: keys.issues(org) });
      void qc.invalidateQueries({ queryKey: keys.issueDetails(org) });
    },
  });
}

/** A project's status updates, newest first (LAUN-196). */
export function useProjectUpdates(projectId: string) {
  const org = useOrgSlug();
  return useQuery({
    queryKey: keys.projectUpdates(org, projectId),
    queryFn: async () => {
      const items: ProjectUpdate[] = [];
      let cursor: string | undefined;
      for (let i = 0; i < MAX_PAGES; i++) {
        const r = await unwrap(
          client.GET('/api/v1/orgs/{org}/projects/{project}/updates', {
            params: { path: { org, project: projectId }, query: { limit: 50, cursor } },
          }),
        );
        items.push(...r.items);
        if (!r.nextCursor) break;
        cursor = r.nextCursor;
      }
      return items;
    },
    staleTime: 30_000,
  });
}

/** Post an update. The body is sent as typed. One Idempotency-Key per attempt: an update is permanent. */
export function useCreateProjectUpdate(projectId: string) {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    mutationFn: ({ body, key }: { body: components['schemas']['CreateProjectUpdateInput']; key: string }) =>
      unwrap(
        client.POST('/api/v1/orgs/{org}/projects/{project}/updates', {
          params: { path: { org, project: projectId }, header: { 'Idempotency-Key': key } },
          body,
        }),
      ),
    onSuccess: () => void qc.invalidateQueries({ queryKey: keys.projectUpdates(org, projectId) }),
  });
}

/** Edit an update (its author only; LAUN-280). Sends only the fields that changed. */
export function useEditProjectUpdate(projectId: string) {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    mutationFn: ({ id, body }: { id: string; body: components['schemas']['EditProjectUpdateInput'] }) =>
      unwrap(
        client.PATCH('/api/v1/orgs/{org}/projects/{project}/updates/{update}', {
          params: { path: { org, project: projectId, update: id } },
          body,
        }),
      ),
    onSuccess: () => void qc.invalidateQueries({ queryKey: keys.projectUpdates(org, projectId) }),
  });
}

/** Delete an update (its author, or an org admin; LAUN-280). */
export function useDeleteProjectUpdate(projectId: string) {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    mutationFn: (id: string) =>
      unwrap(
        client.DELETE('/api/v1/orgs/{org}/projects/{project}/updates/{update}', {
          params: { path: { org, project: projectId, update: id } },
        }),
      ),
    onSuccess: () => void qc.invalidateQueries({ queryKey: keys.projectUpdates(org, projectId) }),
  });
}

type AvatarType = 'image/png' | 'image/jpeg' | 'image/gif' | 'image/webp';

/** Set or replace a project's logo (LAUN-162): prepare, PUT the bytes to the store, confirm. */
export function useSetProjectAvatar(projectId: string) {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    mutationFn: async (file: File) => {
      const prep = await unwrap(
        client.POST('/api/v1/orgs/{org}/projects/{project}/avatar/prepare', {
          params: { path: { org, project: projectId } },
          body: { contentType: file.type as AvatarType, sizeBytes: file.size },
        }),
      );
      const put = await fetch(prep.uploadUrl, { method: 'PUT', headers: prep.headers, body: file });
      if (!put.ok) throw new Error('upload failed');
      return unwrap(
        client.PUT('/api/v1/orgs/{org}/projects/{project}/avatar', {
          params: { path: { org, project: projectId } },
          body: { uploadKey: prep.uploadKey },
        }),
      );
    },
    onSuccess: (saved: Project) => afterProjectAvatar(qc, org, saved),
  });
}

/** Remove a project's logo. */
export function useClearProjectAvatar(projectId: string) {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    mutationFn: () =>
      unwrap(
        client.DELETE('/api/v1/orgs/{org}/projects/{project}/avatar', {
          params: { path: { org, project: projectId } },
        }),
      ),
    onSuccess: (saved: Project) => afterProjectAvatar(qc, org, saved),
  });
}

/** The new `avatarUrl` (and its `?v`) must show in the detail, the list, the pickers and the issue chips. */
function afterProjectAvatar(qc: QueryClient, org: string, saved: Project) {
  qc.setQueryData(keys.project(org, saved.id), saved);
  void qc.invalidateQueries({ queryKey: keys.projectsAll(org) });
  void qc.invalidateQueries({ queryKey: ['org', org, 'projects'] });
}

/** Every list that shows a project: the all-projects list, the per-team lists and the detail. */
function refreshProjects(qc: QueryClient, org: string) {
  void qc.invalidateQueries({ queryKey: keys.projectsAll(org) });
  void qc.invalidateQueries({ queryKey: ['org', org, 'projects'] });
  // LAUN-370: an initiative page lists its projects under its own key.
  void qc.invalidateQueries({ queryKey: [...keys.initiatives(org), 'projects'] });
}

/** Put a saved project into every list that holds it, so a timeline bar keeps the new dates before any refetch. */
function writeProjectEverywhere(qc: QueryClient, org: string, saved: Project) {
  const swap = (old: Project[] | undefined) =>
    Array.isArray(old) ? old.map((p) => (p.id === saved.id ? saved : p)) : old;
  qc.setQueryData<Project[]>(keys.projectsAll(org), swap);
  qc.setQueriesData<Project[]>({ queryKey: [...keys.initiatives(org), 'projects'] }, swap);
}

/** Delete a project (LAUN-191). Its issues stay and lose the project, so the issue lists refresh too. */
export function useDeleteProject() {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    mutationFn: (projectId: string) =>
      unwrap(
        client.DELETE('/api/v1/orgs/{org}/projects/{project}', {
          params: { path: { org, project: projectId } },
        }),
      ),
    // Only a success drops the cached detail: a 403 or 404 must keep what is on screen.
    onSuccess: (_d, projectId) => qc.removeQueries({ queryKey: keys.project(org, projectId) }),
    onSettled: () => {
      refreshProjects(qc, org);
      void qc.invalidateQueries({ queryKey: keys.issues(org) });
      void qc.invalidateQueries({ queryKey: keys.issueDetails(org) });
    },
  });
}

/** Create a project (LAUN-166). One Idempotency-Key per dialog, so a retry cannot create twice. */
export function useCreateProject() {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    mutationFn: ({ input, idempotencyKey }: { input: CreateProjectInput; idempotencyKey: string }) =>
      unwrap(
        client.POST('/api/v1/orgs/{org}/projects', {
          params: { path: { org }, header: { 'Idempotency-Key': idempotencyKey } },
          body: input,
        }),
      ),
    onSuccess: (saved: Project) => {
      qc.setQueryData(keys.project(org, saved.id), saved);
      refreshProjects(qc, org);
    },
  });
}

/** Edit a project (LAUN-166): PATCH with the `version` the person saw. A 409 also refreshes, so a retry sees the new one. */
export function useUpdateProject(projectId: string) {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    mutationFn: (body: UpdateProjectInput) =>
      unwrap(
        client.PATCH('/api/v1/orgs/{org}/projects/{project}', {
          params: { path: { org, project: projectId } },
          body,
        }),
      ),
    onSuccess: (saved: Project) => qc.setQueryData(keys.project(org, saved.id), saved),
    onSettled: () => {
      void qc.invalidateQueries({ queryKey: keys.project(org, projectId) });
      refreshProjects(qc, org);
    },
  });
}

/**
 * Set the priority of several projects (LAUN-275, decisions-T59). There is no batch route for projects, so this is one
 * PATCH per project, all at once; the answer says how many failed, and the lists refresh either way. 0 clears.
 */
export function useSetProjectsPriority() {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    mutationFn: async ({ ids, priority }: { ids: string[]; priority: number }) => {
      const results = await Promise.allSettled(
        ids.map((project) =>
          unwrap(
            client.PATCH('/api/v1/orgs/{org}/projects/{project}', {
              params: { path: { org, project } },
              body: { priority },
            }),
          ),
        ),
      );
      return { failed: results.filter((r) => r.status === 'rejected').length, total: ids.length };
    },
    onSettled: () => refreshProjects(qc, org),
  });
}

/** The project graph (LAUN-306). The server refreshes today's row on a read; the hourly refetch keeps an open page current. */
export function useProjectGraph(projectId: string) {
  const org = useOrgSlug();
  return useQuery({
    queryKey: keys.projectGraph(org, projectId),
    queryFn: () =>
      unwrap(
        client.GET('/api/v1/orgs/{org}/projects/{project}/graph', {
          params: { path: { org, project: projectId } },
        }),
      ),
    staleTime: 5 * 60_000,
    refetchInterval: 60 * 60_000,
    retry: false,
  });
}

/**
 * Change the dates of one project from the timeline (LAUN-301, decisions-T92 #11): PATCH with the `version` the person
 * saw, and only the changed date fields. The lists refresh either way, so a refusal puts the bar back.
 */
export function useMoveProjectDates() {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    mutationFn: ({
      id,
      version,
      patch,
    }: {
      id: string;
      version: number;
      patch: { startDate?: string | null; targetDate?: string | null };
    }) =>
      unwrap(
        client.PATCH('/api/v1/orgs/{org}/projects/{project}', {
          params: { path: { org, project: id } },
          body: { version, ...patch },
        }),
      ),
    onSuccess: (saved: Project) => {
      qc.setQueryData(keys.project(org, saved.id), saved);
      writeProjectEverywhere(qc, org, saved);
    },
    onSettled: () => refreshProjects(qc, org),
  });
}
