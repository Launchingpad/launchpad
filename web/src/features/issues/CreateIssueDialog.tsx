import { pickableStates } from './pickableStates';
import { flushSync } from 'react-dom';
import { LabelDot } from '../../ui/LabelPill';
import { DateField } from '../../ui/DatePicker';
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { useMilestones } from '../projects/queries';
import { currentMilestoneId, sortMilestones } from '../projects/milestones';
import { Link } from 'react-router-dom';
import { useOrgSlug } from '../../api/org';
import { useIssueTemplates } from '../../api/issueTemplates';
import {
  useCreateIssue,
  useAttachFiles,
  useCreateLabel,
  useCreateRecurringIssue,
  useCycles,
  useIssueDraftApi,
  useLabels,
  useMembers,
  useMyPrefs,
  useProjects,
  useTeamStates,
  useTeams,
} from '../../api/queries';
import { ApiError, errorMessage } from '../../api/errors';
import type { CreateIssueInput, Cycle, Issue, IssueTemplate, Label } from '../../api/types';
import { isTypingTarget } from '../../lib/hotkeys';
import { isSubmitKey, personHint, personName } from '../../lib/prefs';
import { useEmoticons } from '../../lib/emoticons';
import { PRIORITIES } from '../../lib/priority';
import { uuid } from '../../lib/uuid';
import {
  addPendingDelete,
  fromSaved,
  issueDraftEmpty,
  issueDraftKey,
  pendingDeleteKey,
  readDraft,
  removeDraft,
  takePendingDeletes,
  toInput,
  writeDraft,
  type SyncedDraft,
} from '../../lib/drafts';
import { DraftSync, draftSyncSettledWithin } from '../../lib/draftSync';
import { ATTACH_TYPES, ATTACH_OFF, checkFiles } from '../../lib/attachRules';
import { DropOverlay, useFileDrop } from '../../ui/useFileDrop';
import { PersonAvatar } from '../../ui/PersonName';
import { Logo } from '../../ui/Logo';
import { LabelList } from './LabelList';
import { ChipPicker } from '../../ui/ChipPicker';
import { Dialog } from '../../ui/Dialog';
import { useSession } from '../auth/session';
import { Floating } from '../../ui/Floating';
import { PickerList } from '../../ui/Picker';
import {
  IconAttach,
  IconChevron,
  IconClose,
  IconCycle,
  IconExpand,
  IconMore,
  IconProject,
  IconTag,
  IconTemplate,
  IconUser,
  PriorityIcon,
  StatusIcon,
} from '../../ui/Icons';
import { useToast } from '../../ui/Toast';
import { useUi } from '../shell/ui-context';
import { useIssueSearchOptions } from './IssueSearchPicker';
import { useIsOrgAdmin } from '../settings/access';
import { NO_TEAM_TEXT, NO_TEAM_TITLE } from './NoTeamAccess';
import { NO_REPEAT, RepeatFields, repeatBody, repeatValid, type RepeatValue } from '../settings/repeat';
import { recurringSummary } from '../settings/TeamRecurring';
import ui from '../../styles/ui.module.css';

type TemplateOrigin = {
  title?: string;
  description?: string;
  priority?: number;
  estimate?: string;
  assignee?: string;
  project?: string;
  state?: string;
  labels?: string[];
};

export function CreateIssueDialog() {
  const { create } = useUi();
  return create ? <Gate key="create" /> : null;
}

/**
 * LAUN-266 (decisions-T62 #8): the server owns a saved draft. Before the form restores a LOCAL draft that was
 * stored on the server (it carries an id and the `updatedAt` the server gave it), the list of saved drafts is
 * read. The local copy is dropped when the draft is gone from the server (discarded on another device or on the
 * Drafts page), and replaced by the server's text when the server's `updatedAt` is newer (edited on another
 * device). A local draft that never reached the server, a pre-filled link, an opened draft and a list that
 * cannot be read (offline) skip the check.
 */
function Gate() {
  const { create } = useUi();
  const org = useOrgSlug();
  const userId = useSession().data?.user.id;
  const api = useIssueDraftApi();
  const key = userId ? issueDraftKey(userId, org) : undefined;
  const needs = !create?.prefill && !create?.draft && !!key && !!readDraft<SyncedDraft>(key)?.serverAt;
  const [ready, setReady] = useState(!needs);
  useEffect(() => {
    if (!needs) return;
    let live = true;
    void (async () => {
      try {
        // A save of the dialog that just closed, and the list: each waits at most 2 s, then the local copy is
        // used as it is (a hung request must not leave the dialog empty).
        await draftSyncSettledWithin(2000);
        const items = await Promise.race([
          api.list(),
          new Promise<never>((_, no) => setTimeout(() => no(new Error('timeout')), 2000)),
        ]);
        const local = readDraft<SyncedDraft>(key);
        if (local?.id && local.serverAt) {
          const found = items.find((d) => d.id === local.id);
          if (!found) removeDraft(key);
          else if (Date.parse(found.updatedAt) > Date.parse(local.serverAt))
            writeDraft(key, {
              ...fromSaved(found),
              serverAt: found.updatedAt,
              sent: JSON.stringify(toInput(fromSaved(found))),
            });
        }
      } catch {
        /* offline or refused: the local copy is used as it is */
      }
      if (live) setReady(true);
    })();
    return () => {
      live = false;
    };
  }, [needs, api, key]);
  return ready ? <Form /> : null;
}

/** The popovers the form can show. Only one is open at a time. */
type Pop =
  | 'team'
  | 'template'
  | 'status'
  | 'priority'
  | 'assignee'
  | 'labels'
  | 'project'
  | 'milestone'
  | 'parent'
  | 'cycle'
  | 'more'
  | 'repeat';
/** The shortcut letters: only while the dialog is open and no text field has focus. */
const SHORTCUTS: Record<string, Pop> = { s: 'status', p: 'priority', a: 'assignee', l: 'labels' };

const day = (iso: string) => new Date(iso).toLocaleDateString(undefined, { month: 'short', day: 'numeric' });
/** Today's local date as YYYY-MM-DD (the base of "due in N days"). */
const day0 = () => {
  const n = new Date();
  return `${n.getFullYear()}-${String(n.getMonth() + 1).padStart(2, '0')}-${String(n.getDate()).padStart(2, '0')}`;
};
const cycleName = (c: Cycle) => c.name ?? `Cycle ${c.number}`;
/** The cycle that is running now: started, not ended, not completed. */
const currentCycle = (list: Cycle[], now = Date.now()) =>
  list.find((c) => !c.completedAt && Date.parse(c.startsAt) <= now && now < Date.parse(c.endsAt));

function Form() {
  const org = useOrgSlug();
  const toast = useToast();
  const { create, closeCreate, issueCreated } = useUi();
  const teams = useTeams();
  const isAdmin = useIsOrgAdmin();
  // decisions-T20 #73: no team to put an issue in. An admin sees every team (#2), so the org has none; a member
  // may lack access. The dialog stays open with the text and a disabled Create button.
  const noTeams = teams.isSuccess && teams.data.length === 0;
  const noTeamText = isAdmin
    ? 'This organisation has no team yet. An issue needs a team: create one in Settings, Teams.'
    : `${NO_TEAM_TITLE}. ${NO_TEAM_TEXT}`;
  const members = useMembers();
  const prefs = useMyPrefs();
  const createLabel = useCreateLabel();
  const mutation = useCreateIssue();
  const attachFiles = useAttachFiles();
  const fileInput = useRef<HTMLInputElement>(null);
  const busyRef = useRef(false); // covers the create call AND the uploads
  const mountedRef = useRef(true);
  const createdRef = useRef<Issue | null>(null); // set when the create worked and files still wait
  const [busy, setBusy] = useState<'creating' | 'uploading' | null>(null);
  const [created, setCreated] = useState<string | null>(null);
  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
    };
  }, []);
  const key = useRef(uuid()); // one Idempotency-Key per issue, so a retry cannot create twice
  const titleRef = useRef<HTMLTextAreaElement>(null);

  const pre = create?.prefill;
  // LAUN-266: the last unsent issue of this person in this org. A pre-filled link (LAUN-264) neither reads nor
  // writes it: the link wins and the draft stays for the next plain open. Properties that the opener names (the
  // team of the page, a board lane's status, a sub-issue's parent) win over the draft's; the team-bound ones
  // (status, labels, project, cycle, parent) come back only when the draft's team is the team of the form.
  const session = useSession();
  const userId = session.data?.user.id;
  const draftKey = pre || !userId ? undefined : issueDraftKey(userId, org);
  const draftKeyRef = useRef(draftKey);
  draftKeyRef.current = draftKey;
  // A saved draft opened from the Drafts page (LAUN-266 step two) wins over the local copy of the last one.
  const draftApi = useIssueDraftApi();
  const pendingKey = userId ? pendingDeleteKey(userId, org) : undefined;
  const [draft] = useState<SyncedDraft | undefined>(() => {
    const sd = create?.draft;
    if (sd && !pre) return fromSaved(sd);
    return readDraft<SyncedDraft>(draftKey);
  });
  // The id of the saved copy: the draft's own, or a new one at the first save.
  const serverId = useRef<string | undefined>(draft?.id);
  const serverAt = useRef<string | undefined>(
    create?.draft && !pre ? create.draft.updatedAt : draft?.serverAt,
  );
  const synced = useRef(false);
  const fromServer = !!create?.draft && !pre;
  const [saveFailed, setSaveFailed] = useState(false);
  const syncRef = useRef<DraftSync | null>(null);
  if (!syncRef.current) {
    syncRef.current = new DraftSync(
      draftApi,
      (ok, at, id, json) => {
        setSaveFailed(!ok);
        if (!ok || !at) return;
        serverAt.current = at;
        const cur = readDraft<SyncedDraft>(draftKeyRef.current);
        if (cur?.id === id) writeDraft(draftKeyRef.current, { ...cur, serverAt: at, sent: json });
      },
      (id) => addPendingDelete(pendingKeyRef.current, id),
    );
    if (draft?.sent && !fromServer) syncRef.current.lastSent = draft.sent;
  }
  const sync = syncRef.current;
  const pendingKeyRef = useRef(pendingKey);
  pendingKeyRef.current = pendingKey;
  // Once: an opened draft does not silently drop a different unsent local draft (decisions-T62 #9): it is saved
  // to the server first when it never was, so it waits on the Drafts page. And deletes that failed after an
  // earlier Create are tried again.
  useEffect(() => {
    if (fromServer) {
      const other = readDraft<SyncedDraft>(draftKeyRef.current);
      if (other?.id && other.id !== create?.draft?.id && !other.sent && !issueDraftEmpty(other))
        sync.saveOther(other.id, toInput(other));
    }
    for (const id of takePendingDeletes(pendingKeyRef.current)) sync.removeOther(id);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);
  // The tab hides or closes: send a change that waits for its timer, with `keepalive` so the request outlives
  // the page (a body under 64 KiB); the local copy is the fallback.
  useEffect(() => {
    const flush = () => sync.flush(true);
    const hidden = () => document.visibilityState === 'hidden' && flush();
    window.addEventListener('pagehide', flush);
    document.addEventListener('visibilitychange', hidden);
    return () => {
      window.removeEventListener('pagehide', flush);
      document.removeEventListener('visibilitychange', hidden);
      sync.flush(); // the dialog closed within the wait
    };
  }, [sync]);
  // A saved draft's team beats the product page's first-team hint (only an explicit opener team beats the draft).
  const startTeam = (create?.team ?? draft?.team ?? create?.firstTeams?.[0])?.toUpperCase();
  const sameTeam = !!draft && (draft.team ?? '').toUpperCase() === (startTeam ?? '');
  const [restored, setRestored] = useState(!!draft && !issueDraftEmpty(draft));
  const [team, setTeam] = useState<string | undefined>(startTeam);
  const createRecurring = useCreateRecurringIssue(team ?? '');
  const [title, setTitle] = useState(pre?.title ?? draft?.title ?? '');
  const [description, setDescription] = useState(pre?.description ?? draft?.description ?? '');
  const emoDesc = useEmoticons(prefs.convertEmoticons, setDescription);
  const [state, setState] = useState<string>(create?.state ?? (sameTeam ? (draft?.state ?? '') : ''));
  const [priority, setPriority] = useState(pre?.priority ?? draft?.priority ?? 0);
  // LAUN-297 (decisions-T65 #7): "assign new issues to me" presets the assignee, unless the link, the column
  // (create.assignee) or a restored draft already chose one; the person can clear it.
  const me = useSession().data?.user.username;
  const [assignee, setAssignee] = useState<string>(
    create?.assignee ?? draft?.assignee ?? (prefs.autoAssignNew && me ? me : ''),
  );
  const [labelNames, setLabelNames] = useState<string[]>(sameTeam ? (draft?.labels ?? []) : []);
  const [parent, setParent] = useState<string>(create?.parent ?? (sameTeam ? (draft?.parent ?? '') : ''));
  const [cycle, setCycle] = useState(sameTeam ? (draft?.cycle ?? '') : '');
  const cycleTouched = useRef(sameTeam && !!draft?.cycle); // once the person chooses (even "No cycle"), no preselect
  const [project, setProject] = useState(sameTeam ? (draft?.project ?? '') : '');
  // LAUN-279: the milestone of the project. It starts as the current one (a suggestion) until the person chooses.
  const [milestone, setMilestone] = useState('');
  const milestoneTouched = useRef(false);
  // LAUN-255 (decisions-T79): the template the form was filled from. The form is filled here and the request
  // omits `templateId`: what the person sees (and removes) is what is created.
  const [templateId, setTemplateId] = useState('');
  const templateTouched = useRef(false); // once the person picks (even "No template"), no automatic default
  const autoFor = useRef<string | null>(null);
  const [files, setFiles] = useState<File[]>([]);
  const filesRef = useRef(files);
  filesRef.current = files;
  const lockRef = useRef<HTMLDivElement>(null);
  const [dueDate, setDueDate] = useState(draft?.dueDate ?? '');
  // LAUN-392: "Repeat" makes a recurring issue from the new issue (decisions-T125 #1).
  const [repeat, setRepeat] = useState<RepeatValue>(NO_REPEAT);
  const [repeatEl, setRepeatEl] = useState<HTMLButtonElement | null>(null);
  const [estimate, setEstimate] = useState(draft?.estimate ?? '');
  const [error, setError] = useState<string | null>(null);
  // The same news as the toast, inside the dialog node (see `data-live-region` in Toast.tsx).
  const [announce, setAnnounce] = useState('');
  const [more, setMore] = useState(false); // "Create more"
  const [wide, setWide] = useState(false);
  const [pop, setPop] = useState<Pop | null>(null);
  const popRef = useRef(pop);
  popRef.current = pop;
  const [moreEl, setMoreEl] = useState<HTMLButtonElement | null>(null);

  // The team comes from the page or the product (a link, a remembered place); the list holds only the teams the
  // caller sees (T20 #71). A team that is not in it (hidden or deleted, also while the dialog is open after an
  // `access` event) is replaced by the first visible one, or none.
  useEffect(() => {
    if (!teams.data || created) return;
    if (team && teams.data.some((t) => t.key === team)) return;
    const next = teams.data[0]?.key;
    if (next === team) return;
    setTeam(next);
    if (team) {
      // States, cycles, projects and team labels belong to the old team. The parent came with it (a sub-issue of
      // an issue of that team) and may be hidden now: it goes too.
      setState('');
      setCycle('');
      setProject('');
      setMilestone('');
      milestoneTouched.current = false;
      setLabelNames([]);
      setParent('');
      cycleTouched.current = false;
    }
  }, [team, teams.data, created]);
  // The product page lists its own teams first (LAUN-65, T18 #24); the rest keep their order after them.
  const teamOptions = useMemo(() => {
    const first = new Set((create?.firstTeams ?? []).map((k) => k.toUpperCase()));
    const all = (teams.data ?? []).map((t) => ({ id: t.key, label: t.name, hint: t.key }));
    return [
      ...all.filter((o) => first.has(o.id.toUpperCase())),
      ...all.filter((o) => !first.has(o.id.toUpperCase())),
    ];
  }, [teams.data, create?.firstTeams]);
  const teamRow = teams.data?.find((t) => t.key === team);
  const teamText = teamRow ? `${teamRow.key} · ${teamRow.name}` : teams.data ? (team ?? '…') : '…';
  const labels = useLabels(team, !!team);
  // The dialog picks labels by NAME and the server resolves a name to the team's label first (T21 #4), so an
  // org label and a team label of one name show once: the team's.
  const pickableLabels = useMemo(() => {
    const byName = new Map<string, Label>();
    for (const l of labels.data ?? []) {
      const k = l.name.toLowerCase();
      if (!byName.has(k) || l.teamId) byName.set(k, l);
    }
    return [...byName.values()];
  }, [labels.data]);
  const states = useTeamStates(team);
  const stateOptions = useMemo(() => pickableStates(states.data ?? [], teamRow), [states.data, teamRow]);
  const cycles = useCycles(team, !!teamRow?.cyclesEnabled);
  const projects = useProjects(team);
  const templates = useIssueTemplates(!!team, team);
  // The org templates and the chosen team's: a template of another team is refused by the server.
  const teamTemplates = useMemo(
    () => (templates.data ?? []).filter((t) => !t.teamKey || t.teamKey === team),
    [templates.data, team],
  );
  const templateRow = teamTemplates.find((t) => t.id === templateId);
  // LAUN-360 (decisions-T112): a template with sub-issue templates makes one sub-issue each. The box is on when
  // the template is picked; the request names the template in `subIssueTemplateId` (it still omits `templateId`).
  // With a parent the server refuses it (grandchildren), so the box is not offered.
  const subCount = parent ? 0 : (templateRow?.subTemplateIds.length ?? 0);
  const [withSubs, setWithSubs] = useState(true);
  // The fields a template fills, and the value it put there. A field is "free" when it is empty or still holds
  // the template's own value: only a free field is changed by a later template, by "No template" or by a team
  // change. What the person typed or chose is never overwritten, and a template default can be removed by hand
  // (the request carries the form, not the template id; the server then adds nothing).
  const origin = useRef<TemplateOrigin>({});
  const applyTemplate = useCallback(
    (t: IssueTemplate | null) => {
      const o = origin.current;
      const next: TemplateOrigin = {};
      const free = <K extends keyof TemplateOrigin>(k: K, empty: boolean, same: boolean) =>
        empty || (o[k] !== undefined && same);
      const m = t?.assigneeId ? members.data?.find((x) => x.id === t.assigneeId) : undefined;
      const proj = t?.projectId && projects.data?.some((p) => p.id === t.projectId) ? t.projectId : undefined;
      const st = t?.stateId ? stateOptions.find((x) => x.id === t.stateId) : undefined;
      const names = (t?.labelIds ?? [])
        .map((id) => (labels.data ?? []).find((l) => l.id === id)?.name)
        .filter((n): n is string => !!n);
      if (free('title', !title.trim(), title === o.title)) {
        setTitle(t?.title ?? '');
        if (t?.title) next.title = t.title;
      }
      if (free('description', !description.trim(), description === o.description)) {
        setDescription(t?.description ?? '');
        if (t?.description) next.description = t.description;
      }
      if (free('priority', priority === 0, priority === o.priority)) {
        setPriority(t?.priority ?? 0);
        if (t?.priority) next.priority = t.priority;
      }
      if (free('estimate', estimate === '', estimate === o.estimate)) {
        setEstimate(t?.estimate != null ? String(t.estimate) : '');
        if (t?.estimate != null) next.estimate = String(t.estimate);
      }
      if (free('assignee', assignee === '', assignee === o.assignee)) {
        setAssignee(m?.username ?? '');
        if (m) next.assignee = m.username;
      }
      if (free('project', project === '', project === o.project)) {
        setProject(proj ?? '');
        if (proj) next.project = proj;
      }
      if (free('state', state === '', state === o.state)) {
        setState(st?.name ?? '');
        if (st) next.state = st.name;
      }
      if (
        free(
          'labels',
          labelNames.length === 0,
          o.labels !== undefined &&
            o.labels.length === labelNames.length &&
            o.labels.every((n) => labelNames.includes(n)),
        )
      ) {
        setLabelNames(names);
        if (names.length) next.labels = names;
      }
      origin.current = next;
      setTemplateId(t?.id ?? '');
    },
    [
      members.data,
      projects.data,
      stateOptions,
      labels.data,
      title,
      description,
      priority,
      estimate,
      assignee,
      project,
      state,
      labelNames,
    ],
  );
  // LAUN-360 (decisions-T112): "New issue from template" (Shift C) opens the dialog with the Template picker open
  // and no default applied. It waits for the templates; none to pick leaves the dialog as a plain one.
  const pickDone = useRef(false);
  useEffect(() => {
    if (!create?.pickTemplate || pickDone.current || !templates.data) return;
    pickDone.current = true;
    if (teamTemplates.length > 0) setPop('template');
  }, [create?.pickTemplate, templates.data, teamTemplates.length]);
  // The team's default template fills the form once per team, until the person picks, types a title or follows
  // a pre-filled link. It waits for the lists it reads, so a status or label default is not lost.
  const templateDataReady =
    !members.isPending && !projects.isPending && !states.isPending && !labels.isPending;
  useEffect(() => {
    if (create?.pickTemplate) templateTouched.current = true;
    if (!team || created || pre || templateTouched.current || !templates.data || !templateDataReady) return;
    if (autoFor.current === team) return;
    autoFor.current = team;
    const def = templates.data.find((t) => t.teamKey === team && t.isDefault);
    if (def && !title.trim()) applyTemplate(def);
  }, [team, created, pre, create?.pickTemplate, templates.data, templateDataReady, title, applyTemplate]);
  const milestones = useMilestones(project, !!project);
  const milestoneRows = useMemo(() => sortMilestones(milestones.data ?? []), [milestones.data]);
  // LAUN-279: suggest the current milestone of the chosen project, once, unless the person already chose.
  useEffect(() => {
    if (!project || !milestones.data || milestoneTouched.current) return;
    setMilestone(currentMilestoneId(milestones.data) ?? '');
  }, [project, milestones.data]);

  // LAUN-264: the rest of a pre-filled link. Each value is matched against what the caller can read; no match
  // (unknown, hidden, other team) sets nothing and says nothing. The team-bound values (status, labels,
  // project, cycle) apply only when the team of the link is the team in the form, and only once each.
  const preApplied = useRef(new Set<string>());
  // The notice stays until the first edit: typing, or opening any picker.
  const [fromLink, setFromLink] = useState(!!pre);
  useEffect(() => {
    if (pop) setFromLink(false);
  }, [pop]);
  // LAUN-423: the team of the link is only trusted once the teams list has arrived and holds it (a hidden team
  // is not in it). Before that, no assignee, status, label, project or cycle from the link is applied.
  const preTeamOk = !!pre && !!teamRow && (!pre.team || pre.team === team);
  useEffect(() => {
    if (!pre || !preTeamOk || created) return;
    const todo = (k: string) => !preApplied.current.has(k);
    const mark = (k: string) => preApplied.current.add(k);
    if (pre.assignee && todo('assignee') && members.data) {
      mark('assignee');
      const m = members.data.find((x) => x.username.toLowerCase() === pre.assignee!.toLowerCase());
      if (m) setAssignee(m.username);
    }
    if (pre.status && todo('status') && states.data) {
      mark('status');
      const st = stateOptions.find((x) => x.name.toLowerCase() === pre.status!.toLowerCase());
      if (st) setState(st.name);
    }
    if (pre.labels && todo('labels') && labels.data) {
      mark('labels');
      const names = pre.labels
        .map((n) => pickableLabels.find((l) => l.name.toLowerCase() === n.toLowerCase())?.name)
        .filter((n): n is string => !!n);
      if (names.length) setLabelNames([...new Set(names)]);
    }
    if (pre.project && todo('project') && projects.data) {
      mark('project');
      const want = pre.project.toLowerCase();
      const p = projects.data.find(
        (x) =>
          x.state !== 'completed' &&
          x.state !== 'canceled' &&
          (x.id === pre.project || x.name.toLowerCase() === want),
      );
      if (p) setProject(p.id);
    }
    if (pre.cycle && todo('cycle') && teamRow && (!teamRow.cyclesEnabled || cycles.data)) {
      mark('cycle');
      const c = (cycles.data ?? []).find(
        (x) => !x.completedAt && (x.id === pre.cycle || String(x.number) === pre.cycle),
      );
      if (c) {
        cycleTouched.current = true;
        setCycle(c.id);
      }
    }
  }, [
    pre,
    preTeamOk,
    created,
    members.data,
    states.data,
    stateOptions,
    labels.data,
    pickableLabels,
    projects.data,
    cycles.data,
    teamRow,
  ]);

  // LAUN-266: keep the form as a draft while it is open, written at each change (a write is cheap, and a close
  // or a reload a moment later loses nothing). Not once the issue exists, and not for an empty form.
  useEffect(() => {
    if (!draftKey || created || createdRef.current) return;
    const d: SyncedDraft = {
      title,
      description,
      team,
      state: state || undefined,
      priority: priority || undefined,
      assignee: assignee || undefined,
      labels: labelNames.length ? labelNames : undefined,
      parent: parent || undefined,
      project: project || undefined,
      cycle: cycle || undefined,
      dueDate: dueDate || undefined,
      estimate: estimate.trim() || undefined,
    };
    if (issueDraftEmpty(d)) {
      removeDraft(draftKey);
      // The person emptied the form: the saved copy goes too.
      if (serverId.current) {
        sync.remove(serverId.current);
        serverId.current = undefined;
        serverAt.current = undefined;
      }
      return;
    }
    if (!serverId.current) serverId.current = uuid();
    const body = toInput(d);
    // An opened draft is stored as it is: opening it sends nothing and does not touch its date.
    if (!synced.current) {
      synced.current = true;
      if (fromServer) sync.lastSent = JSON.stringify(body);
    }
    const prev = readDraft<SyncedDraft>(draftKey);
    writeDraft(draftKey, {
      ...d,
      id: serverId.current,
      serverAt: serverAt.current,
      sent: prev?.id === serverId.current ? prev.sent : fromServer ? JSON.stringify(body) : undefined,
    });
    sync.schedule(serverId.current, body);
  }, [
    draftKey,
    created,
    title,
    description,
    team,
    state,
    priority,
    assignee,
    labelNames,
    parent,
    project,
    cycle,
    dueDate,
    estimate,
    sync,
    fromServer,
  ]);
  // A restored label, project or cycle may be gone by now (renamed, deleted, completed): once the list is
  // loaded, drop the ones that are not in it, so the form never sends a stale name or id.
  const pruned = useRef({ labels: !draft, project: !draft, cycle: !draft });
  useEffect(() => {
    if (!pruned.current.labels && labels.data) {
      pruned.current.labels = true;
      setLabelNames((cur) => cur.filter((n) => pickableLabels.some((l) => l.name === n)));
    }
    if (!pruned.current.project && projects.data) {
      pruned.current.project = true;
      setProject((cur) => (projects.data.some((p) => p.id === cur) ? cur : ''));
    }
    if (!pruned.current.cycle && teamRow && (!teamRow.cyclesEnabled || cycles.data)) {
      pruned.current.cycle = true;
      setCycle((cur) => ((cycles.data ?? []).some((c) => c.id === cur && !c.completedAt) ? cur : ''));
    }
  }, [labels.data, pickableLabels, projects.data, cycles.data, teamRow]);

  useEffect(() => {
    if (noTeams) setAnnounce(noTeamText);
  }, [noTeams, noTeamText]);

  // The current cycle is preselected when the team has cycles on, until the person chooses.
  useEffect(() => {
    if (cycleTouched.current || cycle || !teamRow?.cyclesEnabled || !cycles.data) return;
    const cur = currentCycle(cycles.data);
    if (cur) setCycle(cur.id);
  }, [cycle, cycles.data, teamRow?.cyclesEnabled]);
  const parentSearch = useIssueSearchOptions({ allowNone: true, noneLabel: 'No parent' });

  // The parent search starts empty each time its popover opens (the list inside starts empty too).
  const resetParentQuery = parentSearch.onQuery;
  useEffect(() => {
    if (pop !== 'parent') resetParentQuery('');
  }, [pop, resetParentQuery]);

  // The "more" panel opens on its first field.
  useEffect(() => {
    if (pop === 'more') document.getElementById('ci-due')?.focus();
  }, [pop]);

  // S, P, A, L open a popover, like Linear. Not while a field has focus, not while one is open.
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.defaultPrevented || e.isComposing || e.ctrlKey || e.metaKey || e.altKey) return;
      if (isTypingTarget(e.target) || popRef.current || createdRef.current) return;
      const target = SHORTCUTS[e.key.toLowerCase()];
      if (!target) return;
      e.preventDefault();
      setPop(target);
    };
    document.addEventListener('keydown', onKey);
    return () => document.removeEventListener('keydown', onKey);
  }, []);

  // LAUN-266: start again from an empty form (the opener's team and properties stay).
  const discardDraft = () => {
    removeDraft(draftKeyRef.current);
    if (serverId.current) {
      sync.remove(serverId.current);
      serverId.current = undefined;
      serverAt.current = undefined;
    }
    setRestored(false);
    setTitle('');
    setDescription('');
    setPriority(0);
    setState(create?.state ?? '');
    setAssignee(create?.assignee ?? '');
    setLabelNames([]);
    setParent(create?.parent ?? '');
    setCycle('');
    cycleTouched.current = false;
    setProject('');
    setDueDate('');
    setEstimate('');
    titleRef.current?.focus();
  };

  // The issue exists but files failed: the form is locked, so a close tells which files were not attached.
  const requestClose = () => {
    const issue = createdRef.current;
    if (issue && filesRef.current.length && !busyRef.current) {
      toast.show(
        `${issue.identifier} was created. Not attached: ${filesRef.current.map((f) => f.name).join(', ')}`,
      );
    }
    closeCreate();
  };

  const submit = useCallback(
    async (e?: React.FormEvent) => {
      e?.preventDefault();
      // One submit at a time, from the create call to the end of the uploads (button, Enter, Cmd+Enter).
      if (busyRef.current) return;
      let issue = createdRef.current;
      let input: CreateIssueInput | undefined;
      if (!issue) {
        if (!title.trim()) {
          setError('Add a title.');
          return;
        }
        if (noTeams) return;
        if (!team) {
          setError('Pick a team.');
          return;
        }
        const raw = estimate.trim();
        if (raw !== '' && !(/^\d+$/.test(raw) && Number(raw) <= 1000)) {
          setError('Estimate must be a whole number from 0 to 1000.');
          return;
        }
        if (!repeatValid(repeat)) {
          setError('Check the repeat: every N must be a whole number in range, and the time must be HH:MM.');
          return;
        }
        const points = estimate.trim() === '' ? NaN : Number(estimate);
        input = {
          team,
          title: title.trim(),
          description: description.trim() || undefined,
          // A lane's state name (LAUN-173) may not exist in the team the person picks: send it only when it does.
          state: state && (!states.data || states.data.some((s) => s.name === state)) ? state : undefined,
          priority,
          assignee: assignee || undefined,
          labels: labelNames.length ? labelNames : undefined,
          parent: parent || undefined,
          projectId: project || undefined,
          milestoneId: project && milestone ? milestone : undefined,
          cycleId: cycle || undefined,
          dueDate: dueDate || undefined,
          estimate: Number.isFinite(points) ? points : undefined,
          subIssueTemplateId: withSubs && subCount > 0 ? templateId : undefined,
        };
      }
      setError(null);
      busyRef.current = true;
      setBusy('creating');
      try {
        if (!issue && input) {
          issue = await mutation.mutateAsync({ idempotencyKey: key.current, input });
          // From here the issue exists: a retry only attaches files, it never creates again.
          createdRef.current = issue;
          removeDraft(draftKeyRef.current); // LAUN-266: the issue exists, the draft is done
          // The saved copy goes after any save still on its way (one chain), and cannot land after the delete.
          if (serverId.current) {
            sync.remove(serverId.current);
            serverId.current = undefined;
            serverAt.current = undefined;
          }
          setRestored(false);
          issueCreated(issue); // LAUN-236: the board's or the list's undo can cancel it
          setCreated(issue.identifier);
          setPop(null);
          if (repeat.mode !== 'none') {
            // The schedule copies the new issue (title, description, priority, estimate, assignee, labels). Its first
            // issue comes at the next due time, so nothing doubles now. A failure leaves the issue made.
            const left = dueDate ? Math.round((Date.parse(dueDate) - Date.parse(day0())) / 864e5) : -1;
            try {
              await createRecurring.mutateAsync({
                issue: issue.identifier,
                ...repeatBody({ ...repeat, mode: repeat.mode }),
                ...(left >= 0 && left <= 365 ? { dueInDays: left } : {}),
              });
            } catch {
              // No Idempotency-Key on this call: after an error the schedule may or may not exist.
              toast.show(
                `${issue.identifier} was created, but its repeat may not have been saved. Check Recurring issues in Settings, or use Make recurring on the issue.`,
                { kind: 'error', ms: 12000 },
              );
            }
          }
          toast.show(`${issue.identifier} created`, {
            action: (
              <Link to={`/${org}/issue/${issue.identifier}`} state={{ issue }}>
                Open
              </Link>
            ),
          });
        }
        if (!issue) return;
        // Files wait for the issue: an upload needs an issue to attach to (T3b). The queue is
        // snapshotted and emptied first, so nothing can upload twice.
        const batch = files;
        let failed: File[] = [];
        const flags = { off: false };
        if (batch.length) {
          setBusy('uploading');
          if (mountedRef.current) setFiles((cur) => cur.filter((f) => !batch.includes(f)));
          failed = await attachFiles(issue.identifier, batch, {
            onFailed: (_f, err) => {
              if (err instanceof ApiError && err.code === 'attachments_unavailable') flags.off = true;
            },
          });
        }
        if (!mountedRef.current) {
          // The dialog was closed meanwhile: do not touch it or close a newer one.
          if (failed.length)
            toast.show(`${issue.identifier}: could not attach ${failed.map((f) => f.name).join(', ')}`);
          return;
        }
        if (failed.length) {
          // Keep the failed files, so the person sees them and can retry or remove them. The dialog
          // stays open, also with Create more on.
          setFiles((cur) => [...failed, ...cur.filter((f) => !batch.includes(f))]);
          setError(
            `${issue.identifier} was created. Could not attach: ${failed.map((f) => f.name).join(', ')}. The issue is locked; Retry attach tries these files only.${flags.off ? ` ${ATTACH_OFF}` : ''}`,
          );
          setAnnounce(`Created ${issue.identifier}. Some files were not attached.`);
          return;
        }
        createdRef.current = null;
        setCreated(null);
        setAnnounce(`Created ${issue.identifier}.${more ? ' The dialog is open for the next issue.' : ''}`);
        if (more) {
          // Stay open: the text goes, the chosen properties stay. A new key makes the next
          // create a new issue (the old key would replay this one).
          key.current = uuid();
          setTitle('');
          setDescription('');
          setRepeat(NO_REPEAT); // a repeat belongs to one issue; never carried to the next
          // Unmount the panel before focusing the title, so a queued blur of the panel cannot take focus.
          flushSync(() => setPop(null));
          titleRef.current?.focus();
        } else {
          closeCreate();
        }
      } catch (err) {
        if (mountedRef.current) setError(errorMessage(err));
        else toast.show(`Could not create "${title.trim()}": ${errorMessage(err)}`);
        // The server keeps a 4xx answer under its key: the same key with the same body replays that
        // answer, with another body it is a 409. So after a refusal the corrected form needs a new key.
        // A network error, a 5xx or an unknown outcome keeps the key, so a retry cannot make two issues.
        if (
          err instanceof ApiError &&
          err.status >= 400 &&
          err.status < 500 &&
          err.code !== 'idempotency_in_progress' &&
          err.code !== 'idempotency_outcome_unknown'
        ) {
          key.current = uuid();
        }
      } finally {
        busyRef.current = false;
        if (mountedRef.current) setBusy(null);
      }
    },
    [
      mutation,
      noTeams,
      title,
      team,
      estimate,
      description,
      state,
      states.data,
      priority,
      assignee,
      labelNames,
      parent,
      cycle,
      project,
      withSubs,
      subCount,
      templateId,
      milestone,
      files,
      attachFiles,
      dueDate,
      repeat,
      createRecurring,
      more,
      toast,
      org,
      closeCreate,
      issueCreated,
      sync,
    ],
  );

  // Once the issue exists the properties cannot change (a retry only attaches files).
  useEffect(() => {
    const el = lockRef.current;
    if (!el) return;
    if (created) {
      // Focus inside the row would fall to <body> when the row turns inert, and the dialog would stop
      // seeing keys (Esc, Tab trap, Cmd+Enter). Move it to the title first.
      if (el.contains(document.activeElement)) titleRef.current?.focus();
      el.setAttribute('inert', '');
    } else el.removeAttribute('inert');
  }, [created]);

  const onModEnter = (e: React.KeyboardEvent) => {
    if (e.nativeEvent.isComposing || e.keyCode === 229) return;
    if (e.key === 'Enter' && (e.metaKey || e.ctrlKey)) {
      e.preventDefault();
      void submit();
    }
  };

  const sel =
    stateOptions.find((s) => s.name === state) ??
    stateOptions.find((s) => s.id === teamRow?.defaultStateId) ??
    stateOptions[0];
  const member = assignee ? members.data?.find((m) => m.username === assignee) : undefined;
  const cycleRow = cycles.data?.find((c) => c.id === cycle);
  const projectRow = projects.data?.find((c) => c.id === project);
  // Running and coming cycles, and the last two finished ones.
  const cycleOptions = (() => {
    const all = cycles.data ?? [];
    const live = all.filter((c) => !c.completedAt).sort((a, b) => a.startsAt.localeCompare(b.startsAt));
    const past = all
      .filter((c) => c.completedAt)
      .sort((a, b) => b.startsAt.localeCompare(a.startsAt))
      .slice(0, 2)
      .reverse();
    return [...past, ...live];
  })();
  // The paperclip and a file drop share this: check the files, queue the good ones, name the others.
  function addPicked(picked: File[]) {
    if (busyRef.current || !picked.length) return;
    const { ok, refused } = checkFiles(picked);
    if (refused) setError(refused);
    if (ok.length) setFiles((cur) => [...cur, ...ok]);
    setAnnounce(
      [
        refused,
        ok.length &&
          `${ok.length === 1 ? `${ok[0]!.name} is` : `${ok.length} files are`} ready to attach when the issue is created.`,
      ]
        .filter(Boolean)
        .join(' '),
    );
  }
  const drop = useFileDrop((dropped) => addPicked(dropped), busy !== null);
  const open = (p: Pop) => ({ open: pop === p, onOpenChange: (v: boolean) => setPop(v ? p : null) });
  const extras = [
    dueDate && `due ${dueDate}`,
    estimate.trim() && `estimate ${estimate.trim()}`,
    parent && `parent ${parent}`,
  ].filter(Boolean);

  return (
    <Dialog
      title="New issue"
      onClose={requestClose}
      onKey={onModEnter}
      width={wide ? 900 : 640}
      plain
      panelProps={drop.zoneProps}
      overlay={drop.active ? <DropOverlay /> : undefined}
      header={
        <div className={ui.createHead}>
          {(teams.data?.length ?? 0) > 1 ? (
            <ChipPicker
              label="Team"
              disabled={!!created}
              display={<span>{teamText}</span>}
              valueText={teamRow ? `${teamRow.key} ${teamRow.name}` : undefined}
              placeholder="Change team…"
              options={teamOptions}
              selected={team ? [team] : []}
              onSelect={(o) => {
                setTeam(o.id);
                // States and cycles belong to a team.
                setState('');
                setCycle('');
                setProject('');
                setMilestone('');
                milestoneTouched.current = false;
                // Team labels belong to a team: the new team's list may not have them (LAUN-101).
                setLabelNames([]);
                // A team template belongs to its team: its fields go (the ones still untouched), and the new
                // team's default may apply (LAUN-255).
                applyTemplate(null);
                templateTouched.current = false;
                cycleTouched.current = false;
              }}
              {...open('team')}
            />
          ) : (
            <span className={`${ui.chipBtn} ${ui.chipStatic} ${ui.createTeam}`} title={teamRow?.name}>
              <span>{teamText}</span>
            </span>
          )}
          <span aria-hidden="true" className={ui.hint}>
            ›
          </span>
          <span className={ui.createHeadTitle}>New issue</span>
          <button
            type="button"
            className={`${ui.btn} ${ui.ghost} ${ui.icon}`}
            aria-label={wide ? 'Make the dialog smaller' : 'Make the dialog larger'}
            aria-pressed={wide}
            onClick={() => setWide((w) => !w)}
          >
            <IconExpand />
          </button>
          <button
            type="button"
            className={`${ui.btn} ${ui.ghost} ${ui.icon}`}
            aria-label="Close"
            onClick={requestClose}
          >
            <IconClose />
          </button>
        </div>
      }
      footer={
        <div className={ui.createFoot}>
          <input
            ref={fileInput}
            type="file"
            multiple
            hidden
            accept={ATTACH_TYPES.join(',')}
            data-testid="attach-input"
            onChange={(e) => {
              const picked = Array.from(e.target.files ?? []);
              e.target.value = '';
              addPicked(picked);
            }}
          />
          <button
            type="button"
            className={ui.attachBtn}
            aria-label="Attach files"
            title="Attach files (uploaded when the issue is created)"
            disabled={busy !== null}
            onClick={() => fileInput.current?.click()}
          >
            <IconAttach />
          </button>
          <div className={ui.createFootEnd}>
            <button
              type="button"
              role="switch"
              aria-checked={more}
              className={ui.switchBtn}
              onClick={() => setMore((m) => !m)}
            >
              <span className={ui.switchTrack} aria-hidden="true" />
              Create more
            </button>
            <button
              type="submit"
              form="create-issue"
              className={`${ui.btn} ${ui.primary}`}
              disabled={busy !== null || (noTeams && !created)}
              aria-describedby={noTeams && !created ? 'create-issue-no-team' : undefined}
            >
              {busy === 'creating'
                ? 'Creating…'
                : busy === 'uploading'
                  ? 'Uploading…'
                  : created
                    ? 'Retry attach'
                    : 'Create issue'}
            </button>
          </div>
        </div>
      }
    >
      {noTeams && !created && (
        // Announced through the dialog's live region (below), which is in the page before the text comes.
        <p id="create-issue-no-team" className={`${ui.banner} ${ui.createNoTeam}`}>
          {noTeamText}
        </p>
      )}
      {saveFailed && !created && (
        <p role="status" className={ui.banner}>
          Not saved to your other devices. It stays in this browser.
        </p>
      )}
      {restored && !created && (
        <p role="status" className={ui.banner}>
          Draft restored.{' '}
          <button type="button" className={`${ui.btn} ${ui.ghost}`} onClick={discardDraft}>
            Discard draft
          </button>
        </p>
      )}
      {fromLink && !created && (
        <p role="status" className={ui.banner}>
          Filled in from a link. Check it before you create.
        </p>
      )}
      <form id="create-issue" onSubmit={submit} onInput={() => setFromLink(false)}>
        {/* A one-line field that grows: a long title wraps and stays readable. Enter creates, as before. */}
        <textarea
          ref={titleRef}
          data-autofocus
          rows={1}
          aria-label="Title"
          className={`${ui.createTitle}`}
          readOnly={!!created}
          value={title}
          maxLength={500}
          onChange={(e) => setTitle(e.target.value.replace(/\s*\n+\s*/g, ' '))}
          onKeyDown={(e) => {
            if (
              e.key === 'Enter' &&
              !e.shiftKey &&
              !e.metaKey &&
              !e.ctrlKey &&
              !e.nativeEvent.isComposing &&
              e.keyCode !== 229
            ) {
              e.preventDefault();
              void submit();
            }
          }}
          placeholder="Issue title"
        />
        <textarea
          aria-label="Description"
          className={ui.createDesc}
          readOnly={!!created}
          value={description}
          onChange={emoDesc.onChange}
          onKeyDown={(e) => {
            if (emoDesc.onKeyDown(e)) return;
            // LAUN-297: with "Enter sends" the description sends too (Shift+Enter is a new line). The
            // Cmd/Ctrl+Enter send is the dialog's own key handler.
            if (
              prefs.submitKey === 'enter' &&
              !e.metaKey &&
              !e.ctrlKey &&
              isSubmitKey(e.nativeEvent, 'enter')
            ) {
              e.preventDefault();
              void submit();
            }
          }}
          placeholder="Add description…"
        />
        <div ref={lockRef} className={`${ui.chipRow} ${ui.createChips}`} role="group" aria-label="Properties">
          {teamTemplates.length > 0 && (
            <ChipPicker
              label="Template"
              display={
                <>
                  <IconTemplate />
                  <span>{templateRow?.name ?? 'Template'}</span>
                </>
              }
              valueText={templateRow?.name}
              unset={!templateRow}
              placeholder="Pick a template…"
              options={[
                { id: '', label: 'No template', icon: <IconTemplate /> },
                ...teamTemplates.map((t) => ({
                  id: t.id,
                  label: t.name,
                  hint: t.teamKey ?? 'Whole org',
                  icon: <IconTemplate />,
                })),
              ]}
              selected={[templateId]}
              onSelect={(o) => {
                templateTouched.current = true;
                setWithSubs(true);
                const t = teamTemplates.find((x) => x.id === o.id);
                applyTemplate(t ?? null);
                setAnnounce(t ? `Template ${t.name} applied.` : 'No template.');
              }}
              {...open('template')}
            />
          )}
          {subCount > 0 && (
            <label className={ui.hint} style={{ display: 'flex', gap: 6, alignItems: 'center' }}>
              <input
                type="checkbox"
                checked={withSubs}
                disabled={!!created}
                onChange={(e) => setWithSubs(e.target.checked)}
              />
              {`Also create ${subCount} sub-issue${subCount === 1 ? '' : 's'}`}
            </label>
          )}
          <ChipPicker
            label="Status"
            shortcut="S"
            display={
              <>
                {sel && <StatusIcon type={sel.type} color={sel.color} name={sel.name} />}
                <span>{sel?.name ?? 'Status'}</span>
              </>
            }
            valueText={sel?.name}
            unset={!sel}
            placeholder="Set status…"
            options={stateOptions.map((s) => ({
              id: s.name,
              label: s.name,
              icon: <StatusIcon type={s.type} color={s.color} name={s.name} />,
            }))}
            selected={sel ? [sel.name] : []}
            onSelect={(o) => setState(o.id)}
            {...open('status')}
          />
          <ChipPicker
            label="Priority"
            shortcut="P"
            display={
              <>
                <PriorityIcon priority={priority} />
                <span>
                  {priority ? (PRIORITIES.find((p) => p.value === priority)?.label ?? '') : 'Priority'}
                </span>
              </>
            }
            valueText={priority ? PRIORITIES.find((p) => p.value === priority)?.label : undefined}
            unset={priority === 0}
            placeholder="Set priority…"
            options={PRIORITIES.map((p) => ({
              id: String(p.value),
              label: p.label,
              icon: <PriorityIcon priority={p.value} />,
            }))}
            selected={[String(priority)]}
            onSelect={(o) => setPriority(Number(o.id))}
            {...open('priority')}
          />
          <ChipPicker
            label="Assignee"
            shortcut="A"
            display={
              <>
                {assignee ? (
                  <PersonAvatar person={member ?? { name: assignee, username: assignee }} />
                ) : (
                  <IconUser />
                )}
                <span>
                  {assignee ? (member ? personName(member, prefs.nameDisplay) : assignee) : 'Assignee'}
                </span>
              </>
            }
            valueText={assignee ? (member ? personName(member, prefs.nameDisplay) : assignee) : undefined}
            unset={!assignee}
            placeholder="Assign to…"
            options={[
              { id: '', label: 'No assignee', icon: <IconUser /> },
              ...(members.data ?? []).map((m) => ({
                id: m.username,
                label: personName(m, prefs.nameDisplay),
                hint: personHint(m, prefs.nameDisplay),
                icon: <PersonAvatar person={m} />,
              })),
            ]}
            selected={[assignee]}
            onSelect={(o) => setAssignee(o.id)}
            {...open('assignee')}
          />
          <ChipPicker
            label="Project"
            display={
              <>
                {projectRow ? (
                  <Logo
                    name={projectRow.name}
                    src={projectRow.avatarUrl}
                    emoji={projectRow.emoji}
                    size={16}
                    decorative
                  />
                ) : (
                  <IconProject />
                )}
                <span>{projectRow?.name ?? 'Project'}</span>
              </>
            }
            valueText={projectRow?.name}
            unset={!projectRow}
            placeholder="Set project…"
            options={[
              { id: '', label: 'No project', icon: <IconProject /> },
              ...(projects.data ?? [])
                .filter((p) => p.state !== 'completed' && p.state !== 'canceled')
                .map((p) => ({
                  id: p.id,
                  label: p.name,
                  icon: <Logo name={p.name} src={p.avatarUrl} emoji={p.emoji} size={16} decorative />,
                })),
            ]}
            selected={[project]}
            onSelect={(o) => {
              setProject(o.id);
              setMilestone('');
              milestoneTouched.current = false;
            }}
            {...open('project')}
          />
          {project && milestoneRows.length > 0 && (
            <ChipPicker
              label="Milestone"
              display={<span>{milestoneRows.find((m) => m.id === milestone)?.name ?? 'Milestone'}</span>}
              valueText={milestoneRows.find((m) => m.id === milestone)?.name}
              unset={!milestone}
              placeholder="Set milestone…"
              options={[
                { id: '', label: 'No milestone' },
                ...milestoneRows.map((m) => ({ id: m.id, label: m.name })),
              ]}
              selected={[milestone]}
              onSelect={(o) => {
                milestoneTouched.current = true;
                setMilestone(o.id);
              }}
              {...open('milestone')}
            />
          )}
          <ChipPicker
            label="Labels"
            shortcut="L"
            multi
            display={
              <>
                {labelNames.length ? (
                  labelNames
                    .slice(0, 3)
                    .map((n) => <LabelDot key={n} color={labels.data?.find((l) => l.name === n)?.color} />)
                ) : (
                  <IconTag />
                )}
                <span>
                  {labelNames.length === 0
                    ? 'Labels'
                    : labelNames.length === 1
                      ? labelNames[0]
                      : `${labelNames.length} labels`}
                </span>
              </>
            }
            valueText={labelNames.length ? labelNames.join(', ') : undefined}
            unset={labelNames.length === 0}
            placeholder="Add labels…"
            options={[]}
            renderList={(list) => (
              <LabelList
                list={list}
                labels={pickableLabels}
                idOf={(l) => l.name}
                projectId={project || null}
                parent={parent || null}
              />
            )}
            selected={labelNames}
            onSelect={(o) =>
              setLabelNames((n) => (n.includes(o.id) ? n.filter((x) => x !== o.id) : [...n, o.id]))
            }
            onCreate={(name) => {
              // No team yet: the label would be org-wide without anyone meaning it.
              if (!team) return;
              createLabel.mutate(
                { name, team },
                {
                  onSuccess: (l) => setLabelNames((n) => (n.includes(l.name) ? n : [...n, l.name])),
                  onError: (e) => toast.show(errorMessage(e), { kind: 'error' }),
                },
              );
            }}
            {...open('labels')}
          />
          {teamRow?.cyclesEnabled && (
            <ChipPicker
              label="Cycle"
              display={
                <>
                  <IconCycle />
                  <span>{cycleRow ? cycleName(cycleRow) : 'Cycle'}</span>
                </>
              }
              valueText={cycleRow ? cycleName(cycleRow) : undefined}
              unset={!cycleRow}
              placeholder="Set cycle…"
              options={[
                { id: '', label: 'No cycle', icon: <IconCycle /> },
                ...cycleOptions.map((c) => ({
                  id: c.id,
                  label: cycleName(c),
                  hint: `${day(c.startsAt)} – ${day(c.endsAt)}`,
                  icon: <IconCycle />,
                })),
              ]}
              selected={[cycle]}
              onSelect={(o) => {
                cycleTouched.current = true;
                setCycle(o.id);
              }}
              {...open('cycle')}
            />
          )}
          <button
            ref={setMoreEl}
            type="button"
            className={`${ui.chipBtn} ${extras.length ? '' : ui.chipUnset}`}
            aria-haspopup="dialog"
            aria-expanded={pop === 'more'}
            aria-label={extras.length ? `More options: ${extras.join(', ')}` : 'More options'}
            onMouseDown={(e) => {
              if (pop === 'more') e.preventDefault(); // focus must not fall to the dialog node
            }}
            onClick={() => {
              if (pop === 'more') moreEl?.focus(); // focus first, then close: focus must not drop to the body
              setPop(pop === 'more' ? null : 'more');
            }}
            onKeyDown={(e) => {
              if (pop === 'more' && e.key === 'Escape') {
                e.stopPropagation();
                e.preventDefault();
                setPop(null);
              }
            }}
          >
            <IconMore />
            {extras.length > 0 && <span>{extras.length}</span>}
          </button>
          <button
            ref={setRepeatEl}
            type="button"
            className={`${ui.chipBtn} ${repeat.mode === 'none' ? ui.chipUnset : ''}`}
            aria-haspopup="dialog"
            aria-expanded={pop === 'repeat'}
            aria-label={
              repeat.mode === 'none'
                ? 'Repeat'
                : `Repeat: ${recurringSummary({ frequency: repeat.mode, ...repeat })}`
            }
            onMouseDown={(e) => {
              if (pop === 'repeat') e.preventDefault();
            }}
            onClick={() => {
              if (pop === 'repeat') repeatEl?.focus();
              setPop(pop === 'repeat' ? null : 'repeat');
            }}
            onKeyDown={(e) => {
              if (pop === 'repeat' && e.key === 'Escape') {
                e.stopPropagation();
                e.preventDefault();
                setPop(null);
              }
            }}
          >
            <span aria-hidden="true">↻</span>
            <span>
              {repeat.mode === 'none' ? 'Repeat' : recurringSummary({ frequency: repeat.mode, ...repeat })}
            </span>
          </button>
          {pop === 'repeat' && repeatEl && (
            <Floating
              anchor={repeatEl}
              label="Repeat"
              width={300}
              onClose={(restore) => {
                if (restore) repeatEl.focus();
                setPop(null);
              }}
            >
              <div className={ui.moreForm} role="group" aria-label="Repeat">
                <RepeatFields value={repeat} onChange={setRepeat} idPrefix="ci-repeat" allowNone />
                <p className={ui.hint}>
                  {repeat.mode === 'none'
                    ? 'The issue is made once.'
                    : 'This issue is made now. A copy follows at each due time, from the next one. Edit it in Settings, Teams, Recurring issues.'}
                </p>
              </div>
            </Floating>
          )}
          {pop === 'more' && moreEl && (
            <Floating
              anchor={moreEl}
              label="More options"
              width={280}
              onClose={(restore) => {
                if (restore) moreEl.focus();
                setPop(null);
              }}
            >
              <div className={ui.moreForm} role="group" aria-label="More options">
                <div className={ui.field}>
                  <label htmlFor="ci-due">Due date</label>
                  <DateField
                    id="ci-due"
                    name="Due date"
                    className={ui.input}
                    value={dueDate}
                    onChange={setDueDate}
                  />
                </div>
                <div className={ui.field}>
                  <label htmlFor="ci-est">Estimate (points)</label>
                  <input
                    id="ci-est"
                    type="number"
                    min={0}
                    max={1000}
                    step={1}
                    className={ui.input}
                    value={estimate}
                    onChange={(e) => setEstimate(e.target.value)}
                  />
                </div>
                <button
                  type="button"
                  className={ui.moreRow}
                  aria-haspopup="listbox"
                  onClick={() => setPop('parent')}
                >
                  <span>Parent issue{parent ? `: ${parent}` : ''}</span>
                  <IconChevron />
                </button>
                <button
                  type="button"
                  className={`${ui.btn} ${ui.ghost}`}
                  disabled={!dueDate && !estimate}
                  onClick={() => {
                    setDueDate('');
                    setEstimate('');
                    // Focus must not sit on a button that has just disabled itself.
                    document.getElementById('ci-due')?.focus();
                  }}
                >
                  Clear both
                </button>
              </div>
            </Floating>
          )}
        </div>
        {files.length > 0 && (
          <ul className={ui.attachList} aria-label="Files to attach">
            {files.map((f, i) => (
              <li key={`${f.name}-${i}`} className={ui.attachItem}>
                <span>{f.name}</span>
                <button
                  type="button"
                  className={ui.attachRemove}
                  aria-label={`Remove ${f.name}`}
                  disabled={busy !== null}
                  onClick={() => setFiles((cur) => cur.filter((_, j) => j !== i))}
                >
                  <IconClose width={12} height={12} />
                </button>
              </li>
            ))}
          </ul>
        )}
        {pop === 'parent' && moreEl && (
          <Floating
            anchor={moreEl}
            label="Parent issue"
            onClose={(restore) => {
              if (restore) moreEl.focus();
              setPop(null);
            }}
          >
            <PickerList
              ariaLabel="Parent issue"
              placeholder="Set parent…"
              remote
              options={parentSearch.options}
              onQuery={parentSearch.onQuery}
              loading={parentSearch.loading}
              emptyText={parentSearch.emptyText}
              selected={parent ? [parent] : []}
              onSelect={(o) => {
                setParent(o.id);
                moreEl.focus();
                setPop(null);
              }}
            />
          </Floating>
        )}
        <div className="sr-only" role="status" aria-live="polite" aria-atomic="true">
          {announce}
        </div>
        {error && (
          <p role="alert" className={`${ui.banner} ${ui.errorBanner}`} style={{ marginTop: 12 }}>
            {error}
          </p>
        )}
      </form>
    </Dialog>
  );
}
