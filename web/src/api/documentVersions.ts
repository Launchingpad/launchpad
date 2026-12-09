import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useOrgSlug } from './org';
import { client, unwrap } from './client';
import { keys } from './keys';
import { uuid } from '../lib/uuid';

/** The versions of a document, newest first, without text (LAUN-303). */
export function useDocumentVersions(ref: string) {
  const org = useOrgSlug();
  return useQuery({
    queryKey: keys.documentVersions(org, ref),
    queryFn: async () =>
      (
        await unwrap(
          client.GET('/api/v1/orgs/{org}/documents/{document}/versions', {
            params: { path: { org, document: ref } },
          }),
        )
      ).items,
  });
}

/** One version with its text. */
export function useDocumentVersion(ref: string, versionId: string | null) {
  const org = useOrgSlug();
  return useQuery({
    queryKey: keys.documentVersion(org, ref, versionId ?? ''),
    enabled: versionId !== null,
    queryFn: () =>
      unwrap(
        client.GET('/api/v1/orgs/{org}/documents/{document}/versions/{version}', {
          params: { path: { org, document: ref, version: versionId! } },
        }),
      ),
  });
}

/** A restore is a normal document update: the history and the document refetch. */
export function useRestoreDocumentVersion(ref: string) {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    mutationFn: (versionId: string) =>
      unwrap(
        client.POST('/api/v1/orgs/{org}/documents/{document}/versions/{version}/restore', {
          params: {
            path: { org, document: ref, version: versionId },
            header: { 'Idempotency-Key': uuid() },
          },
        }),
      ),
    onSettled: () => {
      void qc.invalidateQueries({ queryKey: ['org', org, 'document', ref] });
    },
  });
}

/**
 * Resolve (true) or reopen (false) a comment thread: of a document (`ref` is the document) or, with
 * kind 'issue' (LAUN-261, decisions-T60), of an issue (`ref` is its identifier). Same routes.
 */
export function useResolveThread(ref: string, kind: 'document' | 'issue' = 'document') {
  const qc = useQueryClient();
  const org = useOrgSlug();
  return useMutation({
    mutationFn: ({ commentId, resolved }: { commentId: string; resolved: boolean }) =>
      unwrap(
        resolved
          ? client.POST('/api/v1/orgs/{org}/comments/{comment}/resolve', {
              params: { path: { org, comment: commentId } },
            })
          : client.POST('/api/v1/orgs/{org}/comments/{comment}/unresolve', {
              params: { path: { org, comment: commentId } },
            }),
      ),
    onSettled: () => {
      void qc.invalidateQueries({
        queryKey: kind === 'issue' ? keys.comments(org, ref) : ['org', org, 'document', ref],
      });
    },
  });
}
