// LAUN-288 (decisions-T81): the typed issue filter. The server owns the schema and the caps; the web keeps a
// loose copy so a link or a saved view with a bad value is dropped instead of sent.

export type FilterRule = { field: string; op: string; value?: unknown };
export type FilterNode = { and: FilterNode[] } | { or: FilterNode[] } | { not: FilterNode } | FilterRule;

export const MAX_DEPTH = 4;
export const MAX_NODES = 50;
export const MAX_CHILDREN = 20;
/** At most this many text rules: each scans title and description. */
export const MAX_QUERIES = 3;
/** The longest filter (percent-encoded) the web puts in a URL or a GET query: nginx refuses long request lines. */
export const MAX_URL_BYTES = 3000;

export const encodedLength = (n: FilterNode): number => encodeURIComponent(JSON.stringify(n)).length;
/** The server refuses a longer filter; the web keeps the URL value under it too. */
export const MAX_BYTES = 16 * 1024;

type Kind = 'list' | 'number' | 'bool' | 'date' | 'none' | 'text';

export interface OpSpec {
  op: string;
  label: string;
  kind: Kind;
}

export interface FieldSpec {
  field: string;
  label: string;
  hint?: string;
  /** Numbers in the value list (priority, estimate). */
  numeric?: boolean;
  ops: OpSpec[];
}

const inOps: OpSpec[] = [
  { op: 'in', label: 'is either of', kind: 'list' },
  { op: 'nin', label: 'is not', kind: 'list' },
];
const dateOps: OpSpec[] = [
  { op: 'before', label: 'is before', kind: 'date' },
  { op: 'after', label: 'is on or after', kind: 'date' },
  { op: 'lastDays', label: 'in the last (days)', kind: 'number' },
  { op: 'month', label: 'is in month', kind: 'date' },
  { op: 'quarter', label: 'is in quarter', kind: 'date' },
  { op: 'set', label: 'is set', kind: 'none' },
  { op: 'unset', label: 'is not set', kind: 'none' },
];
const isOps: OpSpec[] = [{ op: 'is', label: 'is', kind: 'bool' }];

export const FIELDS: FieldSpec[] = [
  { field: 'assignee', label: 'Assignee', hint: 'usernames, me, none', ops: inOps },
  { field: 'createdBy', label: 'Creator', hint: 'usernames, me', ops: inOps },
  { field: 'subscriber', label: 'Subscriber', hint: 'me', ops: inOps },
  { field: 'state', label: 'Status', hint: 'names', ops: inOps },
  { field: 'stateType', label: 'Status type', hint: 'backlog, started, ...', ops: inOps },
  { field: 'team', label: 'Team', hint: 'keys', ops: inOps },
  { field: 'product', label: 'Product', hint: 'slugs', ops: inOps },
  { field: 'project', label: 'Project', hint: 'names, none', ops: inOps },
  { field: 'milestone', label: 'Milestone', hint: 'ids, none', ops: inOps },
  { field: 'cycle', label: 'Cycle', hint: 'number, active, none', ops: inOps },
  { field: 'parent', label: 'Parent', hint: 'identifiers, none', ops: inOps },
  {
    field: 'priority',
    label: 'Priority',
    hint: '0-4 or none, urgent, high, medium, low',
    numeric: true,
    ops: inOps,
  },
  {
    field: 'estimate',
    label: 'Estimate',
    hint: 'points, none',
    ops: [
      ...inOps,
      { op: 'lt', label: 'is less than', kind: 'number' },
      { op: 'lte', label: 'is at most', kind: 'number' },
      { op: 'gt', label: 'is more than', kind: 'number' },
      { op: 'gte', label: 'is at least', kind: 'number' },
    ],
  },
  {
    field: 'label',
    label: 'Label',
    hint: 'names',
    ops: [
      { op: 'any', label: 'has any of', kind: 'list' },
      { op: 'all', label: 'has all of', kind: 'list' },
      { op: 'none', label: 'has none of', kind: 'list' },
    ],
  },
  {
    field: 'createdAt',
    label: 'Created',
    hint: 'YYYY-MM-DD, P7D (7 days ago), YYYY-MM, YYYY-Qn',
    ops: dateOps,
  },
  {
    field: 'updatedAt',
    label: 'Updated',
    hint: 'YYYY-MM-DD, P7D (7 days ago), YYYY-MM, YYYY-Qn',
    ops: dateOps,
  },
  {
    field: 'completedAt',
    label: 'Completed',
    hint: 'YYYY-MM-DD, P7D (7 days ago), YYYY-MM, YYYY-Qn',
    ops: dateOps,
  },
  { field: 'dueDate', label: 'Due date', hint: 'YYYY-MM-DD, YYYY-MM, YYYY-Qn', ops: dateOps },
  {
    field: 'addedToCycleAt',
    label: 'Added to cycle',
    hint: 'YYYY-MM-DD, P7D (7 days ago), YYYY-MM, YYYY-Qn',
    ops: dateOps,
  },
  { field: 'blocked', label: 'Blocked', ops: isOps },
  { field: 'blocking', label: 'Blocking', ops: isOps },
  { field: 'duplicate', label: 'Duplicate', ops: isOps },
  { field: 'hasChangeRequest', label: 'Has a change request', ops: isOps },
  { field: 'hasLink', label: 'Has a link', ops: isOps },
  { field: 'hasFile', label: 'Has a file', ops: isOps },
  // LAUN-394 (decisions-T143): the customer filters of LAUN-287 (T110 #8); the server owns the rules.
  { field: 'customer', label: 'Customer', hint: 'names or ids', ops: inOps },
  { field: 'customerTier', label: 'Customer tier', hint: 'names', ops: inOps },
  {
    field: 'customerRevenue',
    label: 'Customer revenue',
    hint: 'a whole number',
    ops: [
      { op: 'lt', label: 'is less than', kind: 'number' },
      { op: 'lte', label: 'is at most', kind: 'number' },
      { op: 'gt', label: 'is more than', kind: 'number' },
      { op: 'gte', label: 'is at least', kind: 'number' },
    ],
  },
  { field: 'hasCustomerRequest', label: 'Has a customer request', ops: isOps },
  { field: 'query', label: 'Text', ops: [{ op: 'contains', label: 'contains', kind: 'text' }] },
];

/** One choice of a value picker: `id` goes in the filter, `label` is what the person reads. */
export interface ValueOption {
  id: string;
  label: string;
}
/** The builder's pickers by field name; a field with no entry keeps the text box. */
export type ValueOptions = Record<string, ValueOption[]>;

/** LAUN-361: values that need no lookup, offered by the pickers of the builder. */
export const STATE_TYPE_OPTIONS = ['triage', 'backlog', 'unstarted', 'started', 'completed', 'canceled'].map(
  (t) => ({ id: t, label: t }),
);
export const PRIORITY_OPTIONS = [
  { id: '0', label: 'No priority' },
  { id: '1', label: 'Urgent' },
  { id: '2', label: 'High' },
  { id: '3', label: 'Medium' },
  { id: '4', label: 'Low' },
];

export const fieldSpec = (field: string): FieldSpec | undefined => FIELDS.find((f) => f.field === field);
export const opSpec = (field: string, op: string): OpSpec | undefined =>
  fieldSpec(field)?.ops.find((o) => o.op === op);

const isObj = (v: unknown): v is Record<string, unknown> =>
  typeof v === 'object' && v !== null && !Array.isArray(v);

/** Why the server would refuse this filter's shape or size, or null. The values are the server's to check. */
export function filterProblem(v: unknown): string | null {
  let count = 0;
  let queries = 0;
  let problem: string | null = null;
  const fail = (m: string): false => {
    problem ??= m;
    return false;
  };
  const walk = (n: unknown, depth: number): boolean => {
    if (depth > MAX_DEPTH)
      return fail(`Groups are nested deeper than ${MAX_DEPTH} levels ("None of" counts as two).`);
    if (++count > MAX_NODES)
      return fail(`The filter has more than ${MAX_NODES} parts (each group and rule counts).`);
    if (!isObj(n)) return fail('Not a filter.');
    const keys = Object.keys(n);
    if (keys.length === 1 && (keys[0] === 'and' || keys[0] === 'or')) {
      const kids = n[keys[0]];
      if (!Array.isArray(kids) || kids.length === 0) return fail('A group is empty.');
      if (kids.length > MAX_CHILDREN) return fail(`A group has more than ${MAX_CHILDREN} members.`);
      return kids.every((k) => walk(k, depth + 1));
    }
    if (keys.length === 1 && keys[0] === 'not') return walk(n.not, depth + 1);
    if (typeof n.field !== 'string' || typeof n.op !== 'string') return fail('Not a filter.');
    if (!keys.every((k) => k === 'field' || k === 'op' || k === 'value')) return fail('Not a filter.');
    if (opSpec(n.field, n.op) === undefined) return fail('Unknown field or operator.');
    if (n.field === 'query' && ++queries > MAX_QUERIES) return fail(`At most ${MAX_QUERIES} text rules.`);
    return true;
  };
  walk(v, 1);
  return problem;
}

export const isFilterNode = (v: unknown): v is FilterNode => filterProblem(v) === null;

/** The filter of a `f=` URL value or a stored view; anything that is not a valid filter is undefined. */
export function parseFilterJson(text: string | null): FilterNode | undefined {
  if (!text || text.length > MAX_BYTES) return undefined; // the server's own cap, so a pasted link cannot send more
  try {
    const v: unknown = JSON.parse(text);
    return isFilterNode(v) ? v : undefined;
  } catch {
    return undefined;
  }
}

export const filterFromUnknown = (v: unknown): FilterNode | undefined => (isFilterNode(v) ? v : undefined);

// ---------- the editor's draft: strings the person types, converted both ways ----------

export type Draft =
  | { kind: 'and' | 'or' | 'none'; children: Draft[] }
  // `items` is the list the pickers edit (LAUN-361): a value that holds a comma stays one value. When it is set
  // it wins over `text` for a list rule; typing in the text box clears it.
  | { kind: 'rule'; field: string; op: string; text: string; items?: string[] };

export const newRule = (): Draft => ({ kind: 'rule', field: 'assignee', op: 'in', text: '' });

function textOf(value: unknown): string {
  if (Array.isArray(value)) return value.map(String).join(', ');
  return value === undefined || value === null ? '' : String(value);
}

export function toDraft(n: FilterNode): Draft {
  if ('and' in n) return { kind: 'and', children: n.and.map(toDraft) };
  if ('or' in n) return { kind: 'or', children: n.or.map(toDraft) };
  if ('not' in n) {
    // none of (a, b) is NOT (a OR b); any other negated node is none of that one node.
    const inner = n.not;
    return { kind: 'none', children: 'or' in inner ? inner.or.map(toDraft) : [toDraft(inner)] };
  }
  const items = Array.isArray(n.value) ? n.value.map(String) : undefined;
  return { kind: 'rule', field: n.field, op: n.op, text: textOf(n.value), ...(items ? { items } : {}) };
}

/** The editor always edits a group: a bare rule becomes the only member of an "all of" group. */
export function rootDraft(n: FilterNode | undefined): Draft {
  if (!n) return { kind: 'and', children: [] };
  const d = toDraft(n);
  return d.kind === 'rule' ? { kind: 'and', children: [d] } : d;
}

function ruleValue(
  field: string,
  op: OpSpec,
  text: string,
  listItems?: string[],
): { ok: boolean; value?: unknown } {
  const t = text.trim();
  switch (op.kind) {
    case 'none':
      return { ok: true };
    case 'bool':
      return { ok: true, value: t !== 'false' };
    case 'number': {
      const n = Number(t);
      return t !== '' && Number.isInteger(n) ? { ok: true, value: n } : { ok: false };
    }
    case 'list': {
      const items = (listItems ?? t.split(',')).map((s) => s.trim()).filter(Boolean);
      if (!items.length) return { ok: false };
      const numeric = fieldSpec(field)?.numeric;
      return {
        ok: true,
        value: numeric ? items.map((s) => (Number.isNaN(Number(s)) ? s : Number(s))) : items,
      };
    }
    default:
      return t ? { ok: true, value: t } : { ok: false };
  }
}

/** The filter of a draft. A rule with no usable value and a group with no member are left out. */
export function fromDraft(d: Draft): FilterNode | undefined {
  if (d.kind === 'rule') {
    const spec = opSpec(d.field, d.op);
    if (!spec) return undefined;
    const v = ruleValue(d.field, spec, d.text, d.items);
    if (!v.ok) return undefined;
    return v.value === undefined
      ? { field: d.field, op: d.op }
      : { field: d.field, op: d.op, value: v.value };
  }
  const kids = d.children.map(fromDraft).filter((k): k is FilterNode => k !== undefined);
  if (!kids.length) return undefined;
  const [only] = kids;
  const one = kids.length === 1 ? only : undefined;
  if (d.kind === 'and') return one ?? { and: kids };
  if (d.kind === 'or') return one ?? { or: kids };
  return { not: one ?? { or: kids } };
}

/** A short line for the chip tooltip: how many rules the filter holds. */
export function ruleCount(n: FilterNode | undefined): number {
  if (!n) return 0;
  if ('and' in n) return n.and.reduce((a, k) => a + ruleCount(k), 0);
  if ('or' in n) return n.or.reduce((a, k) => a + ruleCount(k), 0);
  if ('not' in n) return ruleCount(n.not);
  return 1;
}

const ruleLabel = (r: Extract<Draft, { kind: 'rule' }>): string =>
  `${fieldSpec(r.field)?.label ?? r.field} ${opSpec(r.field, r.op)?.label ?? r.op}`;

/** The rules `fromDraft` leaves out because they have no usable value. */
export function droppedRules(d: Draft): string[] {
  if (d.kind === 'rule') return fromDraft(d) ? [] : [ruleLabel(d)];
  return d.children.flatMap(droppedRules);
}

function ruleText(n: FilterRule): string {
  const f = fieldSpec(n.field)?.label ?? n.field;
  const o = opSpec(n.field, n.op)?.label ?? n.op;
  const v = n.value === undefined ? '' : Array.isArray(n.value) ? n.value.join(', ') : String(n.value);
  return `${f} ${o}${v ? ` ${v}` : ''}`;
}

/** One line that says what the advanced filter does. */
export function summarize(n: FilterNode | undefined): string {
  if (!n) return '';
  const walk = (x: FilterNode, top: boolean): string => {
    if ('and' in x) {
      const t = x.and.map((k) => walk(k, false)).join(' and ');
      return top ? t : `(${t})`;
    }
    if ('or' in x) {
      const t = x.or.map((k) => walk(k, false)).join(' or ');
      return top ? t : `(${t})`;
    }
    if ('not' in x) return `not ${walk(x.not, false)}`;
    return ruleText(x);
  };
  return walk(n, true);
}

/** The flat list parameters a POST /issues/search body cannot carry, written as filter rules (AND). */
export function flatRules(q: {
  team?: string;
  product?: string;
  state?: string;
  assignee?: string;
  label?: string;
  priority?: number;
  query?: string;
  parent?: string;
  cycle?: string;
  project?: string;
  createdBy?: string;
  subscriber?: string;
  blocked?: boolean;
}): FilterRule[] {
  const list = (v: string) =>
    v
      .split(',')
      .map((x) => x.trim())
      .filter(Boolean);
  const out: FilterRule[] = [];
  const add = (field: string, op: string, value: unknown) => out.push({ field, op, value });
  if (q.team) add('team', 'in', [q.team]);
  if (q.product) add('product', 'in', [q.product]);
  if (q.state) add('state', 'in', list(q.state));
  if (q.assignee) add('assignee', 'in', [q.assignee]);
  if (q.label) add('label', 'any', list(q.label));
  if (q.priority !== undefined) add('priority', 'in', [q.priority]);
  if (q.query) add('query', 'contains', q.query);
  if (q.parent) add('parent', 'in', [q.parent]);
  if (q.cycle) add('cycle', 'in', [q.cycle]);
  if (q.project) add('project', 'in', [q.project]);
  if (q.createdBy) add('createdBy', 'in', [q.createdBy]);
  if (q.subscriber) add('subscriber', 'in', [q.subscriber]);
  if (q.blocked !== undefined) add('blocked', 'is', q.blocked);
  return out;
}
