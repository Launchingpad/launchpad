// LAUN-264: pre-filled create-issue links. `/:org/new?title=...&team=ORB&priority=2` opens the New issue dialog
// with those values. A parameter is DATA: it is cut to a length cap, stripped of control characters and only
// ever shown in a field or compared with the lists the caller can already read. It never runs, never becomes
// HTML and never reaches the server unless the person presses Create. An unknown or hidden value is dropped
// without a word (the form falls back to its normal defaults), so a link cannot probe for a team, a person or
// a project the caller cannot see.

export interface Prefill {
  title?: string;
  description?: string;
  /** A team key. The form keeps it only when the team is in the caller's list. */
  team?: string;
  /** A workflow state name of the team. */
  status?: string;
  /** 0 to 4. */
  priority?: number;
  /** A username. */
  assignee?: string;
  /** Label names. */
  labels?: string[];
  /** A project name or id. */
  project?: string;
  /** A cycle number or id. */
  cycle?: string;
}

export const PREFILL_CAPS = { title: 255, description: 4000, name: 100, labels: 10 } as const;

// eslint-disable-next-line no-control-regex
const CONTROL = /[\u0000-\u0008\u000b\u000c\u000e-\u001f\u007f]/g;
// Bidi overrides and isolates and zero-width characters: they make text read as something it is not.
const INVISIBLE = /[\u200b-\u200f\u202a-\u202e\u2066-\u2069\ufeff]/g;

function clean(raw: string | null, max: number, multiline = false): string | undefined {
  if (raw === null) return undefined;
  let v = raw.replace(CONTROL, '').replace(INVISIBLE, '');
  if (!multiline) v = v.replace(/[\r\n\t]+/g, ' ');
  v = v.trim();
  if (!v) return undefined;
  return [...v].slice(0, max).join('');
}

const PRIORITY_WORDS: Record<string, number> = {
  none: 0,
  'no priority': 0,
  urgent: 1,
  high: 2,
  medium: 3,
  low: 4,
};

export function parsePrefill(params: URLSearchParams): Prefill {
  const out: Prefill = {};
  const title = clean(params.get('title'), PREFILL_CAPS.title);
  if (title) out.title = title;
  const description = clean(params.get('description'), PREFILL_CAPS.description, true);
  if (description) out.description = description;
  const team = clean(params.get('team'), 20);
  if (team && /^[A-Za-z][A-Za-z0-9]*$/.test(team)) out.team = team.toUpperCase();
  const status = clean(params.get('status'), PREFILL_CAPS.name);
  if (status) out.status = status;
  const pr = clean(params.get('priority'), 20)?.toLowerCase();
  if (pr !== undefined) {
    const n = /^[0-4]$/.test(pr) ? Number(pr) : PRIORITY_WORDS[pr];
    if (n !== undefined) out.priority = n;
  }
  const assignee = clean(params.get('assignee'), PREFILL_CAPS.name);
  if (assignee) out.assignee = assignee;
  // The rule: ONE `labels` parameter is a comma list (`labels=bug,ui`). Two or more are one label each, commas
  // kept (`labels=a,b&labels=c`); an empty extra `labels=` is how a single name with a comma is written.
  const raw = params.getAll('labels');
  const labels = (raw.length === 1 ? raw[0]!.split(',') : raw)
    .map((l) => clean(l, PREFILL_CAPS.name))
    .filter((l): l is string => !!l);
  if (labels.length) out.labels = [...new Set(labels)].slice(0, PREFILL_CAPS.labels);
  const project = clean(params.get('project'), PREFILL_CAPS.name);
  if (project) out.project = project;
  const cycle = clean(params.get('cycle'), PREFILL_CAPS.name);
  if (cycle) out.cycle = cycle;
  return out;
}

/** The path and query for a pre-filled link (no origin). */
export function prefillPath(org: string, p: Prefill): string {
  const q = new URLSearchParams();
  if (p.title) q.set('title', p.title);
  if (p.description) q.set('description', p.description);
  if (p.team) q.set('team', p.team);
  if (p.status) q.set('status', p.status);
  if (p.priority) q.set('priority', String(p.priority));
  if (p.assignee) q.set('assignee', p.assignee);
  if (p.labels?.length) {
    // Repeated parameters when a name has a comma (and for a lone such name, one empty extra), else a list.
    if (p.labels.some((l) => l.includes(','))) {
      for (const l of p.labels) q.append('labels', l);
      if (p.labels.length === 1) q.append('labels', '');
    } else q.set('labels', p.labels.join(','));
  }
  if (p.project) q.set('project', p.project);
  if (p.cycle) q.set('cycle', p.cycle);
  const s = q.toString();
  return `/${org}/new${s ? `?${s}` : ''}`;
}
