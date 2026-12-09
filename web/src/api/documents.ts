import { useInfiniteQuery, useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { client, unwrap } from './client';
import { keys } from './keys';
import { useOrgSlug } from './org';
import type { Document } from './types';
import { uuid } from '../lib/uuid';

/** The one parent a document list is about (LAUN-381). `org` is every document the caller sees. */
export type DocumentParent =
  | { kind: 'org' }
  | { kind: 'project'; id: string }
  | { kind: 'team'; id: string }
  | { kind: 'issue'; id: string }
  | { kind: 'cycle'; id: string }
  | { kind: 'initiative'; id: string };

const PAGE = 50;

function parentQuery(p: DocumentParent): Record<string, string> {
  switch (p.kind) {
    case 'project':
      return { project: p.id };
    case 'team':
      return { team: p.id };
    case 'issue':
      return { issue: p.id };
    case 'cycle':
      return { cycle: p.id };
    case 'initiative':
      return { initiative: p.id };
    default:
      return {};
  }
}

/** A page of documents, most recently updated first. `content` comes cut to 400 characters (a snippet). */
export function useDocuments(parent: DocumentParent, text: string, enabled = true) {
  const org = useOrgSlug();
  const t = text.trim();
  const filter = { ...parentQuery(parent), query: t };
  return useInfiniteQuery({
    queryKey: keys.documentList(org, filter),
    enabled,
    initialPageParam: undefined as string | undefined,
    queryFn: ({ pageParam }) =>
      unwrap(
        client.GET('/api/v1/orgs/{org}/documents', {
          params: {
            path: { org },
            query: { ...parentQuery(parent), limit: PAGE, cursor: pageParam, ...(t ? { query: t } : {}) },
          },
        }),
      ),
    getNextPageParam: (last) => last.nextCursor ?? undefined,
  });
}

/** One document with its full content, by id or slug. A hidden one is 404, like a missing one. */
export function useDocument(idOrSlug: string, staleTime?: number) {
  const org = useOrgSlug();
  return useQuery({
    queryKey: keys.document(org, idOrSlug),
    queryFn: () =>
      unwrap(
        client.GET('/api/v1/orgs/{org}/documents/{document}', {
          params: { path: { org, document: idOrSlug } },
        }),
      ),
    staleTime,
  });
}

export function useCreateDocument() {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    mutationFn: ({
      title,
      content,
      parent,
      key,
    }: {
      title: string;
      content: string;
      parent: DocumentParent;
      key?: string;
    }) =>
      unwrap(
        client.POST('/api/v1/orgs/{org}/documents', {
          params: { path: { org }, header: { 'Idempotency-Key': key ?? uuid() } },
          body: {
            title,
            ...(content ? { content } : {}),
            ...(parent.kind === 'project' ? { projectId: parent.id } : {}),
            ...(parent.kind === 'team' ? { teamId: parent.id } : {}),
            ...(parent.kind === 'issue' ? { issueId: parent.id } : {}),
            ...(parent.kind === 'cycle' ? { cycleId: parent.id } : {}),
            ...(parent.kind === 'initiative' ? { initiativeId: parent.id } : {}),
          },
        }),
      ),
    onSuccess: () => void qc.invalidateQueries({ queryKey: keys.documentsAll(org) }),
  });
}

/** Edit the title and the content. `version` is the compare-and-swap: a stale one is `409 version_conflict`. */
export function useUpdateDocument() {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    mutationFn: ({
      id,
      version,
      title,
      content,
    }: {
      id: string;
      version: number;
      title: string;
      content: string;
    }) =>
      unwrap(
        client.PATCH('/api/v1/orgs/{org}/documents/{document}', {
          params: { path: { org, document: id } },
          body: { version, title, content },
        }),
      ),
    onSuccess: () => void qc.invalidateQueries({ queryKey: keys.documentsAll(org) }),
  });
}

export function useDocumentComments(documentId: string) {
  const org = useOrgSlug();
  return useQuery({
    queryKey: keys.documentComments(org, documentId),
    queryFn: () =>
      unwrap(
        client.GET('/api/v1/orgs/{org}/documents/{document}/comments', {
          params: { path: { org, document: documentId } },
        }),
      ).then((r) => r.items),
  });
}

export function useCreateDocumentComment(documentId: string) {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    mutationFn: ({ body, key }: { body: string; key: string }) =>
      unwrap(
        client.POST('/api/v1/orgs/{org}/documents/{document}/comments', {
          params: { path: { org, document: documentId }, header: { 'Idempotency-Key': key } },
          body: { body },
        }),
      ),
    onSuccess: () => void qc.invalidateQueries({ queryKey: keys.documentComments(org, documentId) }),
  });
}

export type { Document };

/**
 * LAUN-395 (decisions-T134): the caller's bell on a document. No retry: a 403 (an agent or a team-limited token)
 * or a 404 means "no control", and the page must not wait on it.
 */
export function useDocumentSubscription(documentId: string) {
  const org = useOrgSlug();
  return useQuery({
    queryKey: keys.documentSubscription(org, documentId),
    queryFn: () =>
      unwrap(
        client.GET('/api/v1/orgs/{org}/documents/{document}/subscription', {
          params: { path: { org, document: documentId } },
        }),
      ),
    retry: false,
    refetchOnWindowFocus: false,
  });
}

/** `true` subscribes (PUT), `false` unsubscribes (DELETE). Both are repeat-safe. */
export function useSetDocumentSubscription(documentId: string) {
  const org = useOrgSlug();
  const qc = useQueryClient();
  const key = keys.documentSubscription(org, documentId);
  return useMutation({
    mutationFn: async (subscribed: boolean) => {
      const params = {
        params: { path: { org, document: documentId }, header: { 'Idempotency-Key': uuid() } },
      };
      if (subscribed) {
        qc.setQueryData(
          key,
          await unwrap(client.PUT('/api/v1/orgs/{org}/documents/{document}/subscription', params)),
        );
      } else {
        await unwrap(client.DELETE('/api/v1/orgs/{org}/documents/{document}/subscription', params));
        qc.setQueryData(key, { subscribed: false });
      }
    },
  });
}
