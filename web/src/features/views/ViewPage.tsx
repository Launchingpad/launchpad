import { useMemo, useState } from 'react';
import { Link, useNavigate, useParams } from 'react-router-dom';
import { useAuthedSession } from '../auth/session';
import { ApiError } from '../../api/errors';
import { useOrgSlug } from '../../api/org';
import type { SavedView } from '../../api/types';
import { Dialog } from '../../ui/Dialog';
import { Menu } from '../../ui/Menu';
import { IconMore } from '../../ui/Icons';
import { EmptyState, ErrorState, SkeletonRows } from '../../ui/States';
import { usePageTitle } from '../../lib/documentTitle';
import { IssueBrowser } from '../issues/IssueBrowser';
import type { IssueFilters } from '../issues/filters';
import type { ColumnPrefs } from '../issues/viewPrefs';
import type { DisplayOptions } from '../issues/displayOptions';
import { SaveViewDialog } from './SaveViewDialog';
import { useCreateView, useDeleteView, useSavedView, useUpdateView } from './queries';
import { fromConfig, sameConfig, toConfig } from './viewConfig';
import ui from '../../styles/ui.module.css';
import styles from './views.module.css';

function DeleteViewDialog({ view, onClose }: { view: SavedView; onClose: () => void }) {
  const org = useOrgSlug();
  const nav = useNavigate();
  const del = useDeleteView(view.id);
  const [error, setError] = useState<string | null>(null);
  return (
    <Dialog title={`Delete ${view.name}?`} width={440} onClose={onClose}>
      <p>
        This deletes the view for good.
        {view.scope === 'workspace' ? ' Every member loses it.' : ''} No issue is deleted.
      </p>
      {error && (
        <p role="alert" className={`${ui.banner} ${ui.errorBanner}`}>
          {error}
        </p>
      )}
      <div className={styles.footer}>
        <button type="button" className={`${ui.btn} ${ui.ghost}`} onClick={onClose} data-autofocus>
          Cancel
        </button>
        <button
          type="button"
          className={`${ui.btn} ${ui.danger}`}
          disabled={del.isPending}
          onClick={() =>
            del.mutate(undefined, {
              onSuccess: () => nav(`/${org}/views`), // the hook drops this view's query: no refetch, no "View not found" flash
              onError: (e) =>
                setError(
                  e instanceof ApiError && e.status === 403
                    ? 'You cannot delete this view.'
                    : 'Could not delete the view. Try again.',
                ),
            })
          }
        >
          {del.isPending ? 'Deleting…' : 'Delete view'}
        </button>
      </div>
    </Dialog>
  );
}

/**
 * The body of a view page. The filters and the display choices live in this component's state: a change is
 * temporary until "Save changes" (as in a link to a view, which carries no access and no edits). The page is
 * keyed by the view's version, so a save or a change from the feed starts from the stored view.
 */
function ViewBody({ view }: { view: SavedView }) {
  const org = useOrgSlug();
  const nav = useNavigate();
  const start = useMemo(() => fromConfig(view.config), [view.config]);
  const [filters, setFilters] = useState<IssueFilters>(start.filters);
  const [columns, setColumns] = useState<ColumnPrefs>(start.columns);
  const [display, setDisplay] = useState<DisplayOptions>(start.display);
  const [dialog, setDialog] = useState<'rename' | 'edit' | 'delete' | null>(null);
  const update = useUpdateView(view.id);
  const create = useCreateView();
  const [saveError, setSaveError] = useState(false);
  const { user } = useAuthedSession();
  const isOwner = view.ownerId === user.id;

  const stored = useMemo(
    () => toConfig(start.filters, start.columns, view.scope, start.display),
    [start, view.scope],
  );
  const current = useMemo(
    () => toConfig(filters, columns, view.scope, display),
    [filters, columns, view.scope, display],
  );
  const dirty = !sameConfig(stored, current);

  const duplicate = () =>
    create.mutate(
      {
        name: `${view.name} (copy)`,
        description: view.description,
        scope: 'personal',
        config: toConfig(start.filters, start.columns, 'personal', start.display),
      },
      { onSuccess: (v) => nav(`/${org}/views/${v.id}`) },
    );

  const items = [
    ...(view.canEdit
      ? [
          { label: 'Rename', onSelect: () => setDialog('rename') },
          { label: 'Edit…', onSelect: () => setDialog('edit') },
        ]
      : []),
    { label: 'Duplicate', onSelect: duplicate },
    ...(view.canEdit ? [{ label: 'Delete…', onSelect: () => setDialog('delete'), danger: true }] : []),
  ];

  const title = (
    <div className={styles.head}>
      <nav className={styles.crumb} aria-label="Breadcrumb">
        <Link to={`/${org}/views`}>Views</Link>
        <span aria-hidden="true">›</span>
        <h1 className={styles.crumbName}>{view.name}</h1>
        <span className={styles.scopeTag}>{view.scope === 'workspace' ? 'Workspace' : 'Personal'}</span>
      </nav>
      <span className={styles.grow} />
      {dirty && (
        <div className={styles.dirty}>
          {saveError && (
            <span role="alert" className={styles.hint}>
              Could not save.
            </span>
          )}
          <button
            type="button"
            className={`${ui.btn} ${ui.ghost}`}
            onClick={() => {
              setFilters(start.filters);
              setColumns(start.columns);
              setDisplay(start.display);
            }}
          >
            Reset
          </button>
          {view.canEdit && (
            <button
              type="button"
              className={`${ui.btn} ${ui.primary}`}
              disabled={update.isPending}
              onClick={() => {
                setSaveError(false);
                update.mutate({ config: current }, { onError: () => setSaveError(true) });
              }}
            >
              {update.isPending ? 'Saving…' : 'Save changes'}
            </button>
          )}
        </div>
      )}
      <Menu label="View options" items={items} hideChevron trigger={<IconMore />} align="right" />
    </div>
  );

  return (
    <>
      {title}
      {view.description && (
        <p className={styles.hint} style={{ padding: '0 20px' }}>
          {view.description}
        </p>
      )}
      <IssueBrowser
        filters={filters}
        onChange={setFilters}
        columns={columns}
        onColumnsChange={setColumns}
        display={display}
        onDisplayChange={view.scope === 'personal' ? setDisplay : undefined}
        saveAsView={false}
        emptyTitle="No issues match this view"
      />
      {dialog === 'delete' && <DeleteViewDialog view={view} onClose={() => setDialog(null)} />}
      {(dialog === 'rename' || dialog === 'edit') && (
        <SaveViewDialog
          mode={dialog}
          canScope={isOwner}
          initial={{ name: view.name, description: view.description, scope: view.scope }}
          onSubmit={(v) =>
            update.mutateAsync(
              dialog === 'rename'
                ? { name: v.name }
                : {
                    name: v.name,
                    description: v.description,
                    ...(v.scope !== view.scope
                      ? {
                          scope: v.scope,
                          config: toConfig(start.filters, start.columns, v.scope, start.display),
                        }
                      : {}),
                  },
            )
          }
          onClose={() => setDialog(null)}
        />
      )}
    </>
  );
}

/** One saved view (LAUN-253): the issue list or board re-run with the viewer's own access. */
export function ViewPage() {
  const { view: id = '' } = useParams();
  const q = useSavedView(id);
  usePageTitle(q.data?.name ?? 'View');
  if (q.isPending) return <SkeletonRows />;
  if (q.isError) {
    // A personal view of someone else, another org's view and a deleted one all read the same.
    if (q.error instanceof ApiError && q.error.status === 404) return <EmptyState title="View not found" />;
    return <ErrorState error={q.error} onRetry={() => void q.refetch()} />;
  }
  return <ViewBody key={`${q.data.id}|${q.data.updatedAt}`} view={q.data} />;
}
