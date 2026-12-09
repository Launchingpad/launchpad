import { client, unwrap } from './client';
import { useOrgSlug } from './org';
import type { components } from './schema';

// LAUN-320: the file import (CSV, Jira CSV, Jira JSON). Rules: decisions-T102-file-import.md.

export type ImportFileOptions = components['schemas']['ImportFileOptions'];
export type ImportFileResult = components['schemas']['ImportFileResult'];

/**
 * One request: the part `options` (JSON), then the part `file`. A plain async function, not a mutation:
 * the file stays in the component and is never kept in the query cache. No Idempotency-Key is sent (a
 * re-run is safe by the external id).
 */
export function useImportFile() {
  const org = useOrgSlug();
  return (options: ImportFileOptions, file: File): Promise<ImportFileResult> =>
    unwrap(
      client.POST('/api/v1/orgs/{org}/import/file', {
        params: { path: { org } },
        // The schema types the body as { options, file: string }; the serializer sends the real parts.
        body: { options, file: '' },
        bodySerializer: () => {
          const form = new FormData();
          form.append(
            'options',
            new Blob([JSON.stringify(options)], { type: 'application/json' }),
            'options.json',
          );
          form.append('file', file, 'issues');
          return form;
        },
      }),
    );
}
