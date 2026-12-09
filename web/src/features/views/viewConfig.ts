import type { SavedViewConfig } from '../../api/types';
import { filterFromUnknown } from '../issues/advancedFilter';
import { defaultColumns, type ColumnPrefs } from '../issues/viewPrefs';
import {
  cleanDisplay,
  defaultDisplay,
  isDefaultDisplay,
  toServerDisplay,
  type DisplayOptions,
} from '../issues/displayOptions';
import {
  GROUP_KEYS,
  defaultSort,
  emptyFilters,
  type IssueFilters,
  type SortKey,
  type ViewKey,
} from '../issues/filters';

/** The one config version the server accepts today (LAUN-288 and LAUN-289 add versions and migrate the blob). */
export const VIEW_VERSION = 1;

type Filters = Record<string, unknown>;

/** The filters part of a view: only the values that are set. Display choices are not filters. */
export function filtersObject(f: IssueFilters): Filters {
  const o: Filters = {};
  if (f.team) o.team = f.team;
  if (f.product) o.product = f.product;
  if (f.state.length) o.state = f.state;
  if (f.assignee) o.assignee = f.assignee;
  if (f.project) o.project = f.project;
  if (f.label.length) o.label = f.label;
  if (f.priority !== undefined) o.priority = f.priority;
  if (f.q.trim()) o.q = f.q.trim();
  if (f.adv) o.adv = f.adv;
  return o;
}

const strings = (v: unknown): string[] =>
  Array.isArray(v) ? v.filter((x): x is string => typeof x === 'string') : [];
const str = (v: unknown): string | undefined => (typeof v === 'string' && v !== '' ? v : undefined);

/**
 * The saved config of the current filters. A workspace view keeps the filters only: the server drops the rest,
 * so the web does not send it (decisions-T58 #3).
 */
export function toConfig(
  f: IssueFilters,
  columns: ColumnPrefs,
  scope: 'personal' | 'workspace',
  /** LAUN-365: the display options (decisions-T130 #5). A personal view only; the defaults are not stored. */
  display: DisplayOptions = defaultDisplay,
): SavedViewConfig {
  const config: SavedViewConfig = { version: VIEW_VERSION, filters: filtersObject(f) };
  if (scope === 'personal') {
    config.layout = f.view;
    config.sort = f.sort;
    // The milestone group stays on the device: the saved-view enum has no such value (T66).
    if (f.group !== 'milestone' && f.group !== 'delegate') config.groupBy = f.group;
    if (columns.hideEmpty) config.hideEmpty = true;
    if (columns.hidden.length) config.hiddenColumns = columns.hidden;
    if (!isDefaultDisplay(display)) config.display = toServerDisplay(display);
  }
  return config;
}

/** Filters and display choices from a stored config. A value the web does not know is dropped (a newer build wrote it). */
export function fromConfig(c: SavedViewConfig): {
  filters: IssueFilters;
  columns: ColumnPrefs;
  display: DisplayOptions;
} {
  const raw = (c.filters ?? {}) as Filters;
  const priority =
    typeof raw.priority === 'number' && Number.isInteger(raw.priority) ? raw.priority : undefined;
  const view: ViewKey = c.layout === 'board' ? 'board' : 'list';
  const sort: SortKey =
    c.sort === 'created' || c.sort === 'priority' || c.sort === 'manual' || c.sort === 'updated'
      ? c.sort
      : defaultSort(view);
  return {
    filters: {
      ...emptyFilters,
      team: str(raw.team),
      product: str(raw.product),
      state: strings(raw.state),
      assignee: str(raw.assignee),
      project: str(raw.project),
      label: strings(raw.label),
      priority: priority !== undefined && priority >= 0 && priority <= 4 ? priority : undefined,
      q: str(raw.q) ?? '',
      adv: filterFromUnknown(raw.adv),
      sort,
      view,
      group: GROUP_KEYS.find((g) => g === c.groupBy) ?? 'state',
    },
    columns: { ...defaultColumns, hideEmpty: c.hideEmpty === true, hidden: strings(c.hiddenColumns) },
    display: cleanDisplay(c.display),
  };
}

/** The same view, for the "Save changes" button: compares what a scope stores. */
export function sameConfig(a: SavedViewConfig, b: SavedViewConfig): boolean {
  return JSON.stringify(a) === JSON.stringify(b);
}
