import { useMemo, useRef, useState } from 'react';
import { useCycles, useTeams } from '../../api/queries';
import { useOrgSlug } from '../../api/org';
import { useInitiativesByProject, type InitiativesByProject } from '../../api/initiatives';
import { useProjectDependencyReads } from '../../api/projectDependencies';
import type { Project } from '../../api/types';
import { EmptyState } from '../../ui/States';
import { ProjectTimeline } from './ProjectTimeline';
import { TimelineControls } from './TimelineControls';
import { defaultView, parseView, type ProjectView } from './projectsView';
import { todayString } from './projects';
import { useProjectStatuses } from '../../api/projectStatuses';
import { useAllMilestones } from './queries';
import { edgesFromReads, type TlGroup } from './timeline';

/** Remembered in the browser, one view shared by the team and initiative timelines (decisions-T139 #3). */
export const SCOPED_TIMELINE_KEY = 'launchpad.timeline.view.v1';

function readScoped(): ProjectView {
  try {
    return parseView(localStorage.getItem(SCOPED_TIMELINE_KEY));
  } catch {
    return defaultView();
  }
}

function writeScoped(v: ProjectView): void {
  try {
    localStorage.setItem(SCOPED_TIMELINE_KEY, JSON.stringify(v));
  } catch {
    /* not remembered */
  }
}

/**
 * LAUN-370 (decisions-T139): the T92 timeline for a list of projects that a page owns (a team's, an initiative's).
 * `projects` must already be what the caller may see; this component adds only the layers (milestones, cycles,
 * dependencies, initiative groups) and the controls. Milestones come from the org-wide read and are dropped for a
 * project that is not in `projects`.
 */
export function ScopedTimeline({ projects, today = todayString() }: { projects: Project[]; today?: string }) {
  const org = useOrgSlug();
  const [view, setView] = useState(readScoped);
  const change = (v: ProjectView) => {
    setView(v);
    writeScoped(v);
  };
  const teams = useTeams();
  const statuses = useProjectStatuses();
  const milestones = useAllMilestones(true);
  const cycleTeams = useMemo(() => (teams.data ?? []).filter((t) => t.cyclesEnabled), [teams.data]);
  const cycleTeam = cycleTeams.some((t) => t.key === view.tlCycleTeam) ? view.tlCycleTeam : '';
  const cycles = useCycles(cycleTeam || undefined, !!cycleTeam);
  const show = useMemo(() => new Set(view.tlShow), [view.tlShow]);
  const hasDependencyData = projects.some((p) => p.dependencies.blocks + p.dependencies.blockedBy > 0);
  const depReads = useProjectDependencyReads(projects, show.has('dependencies'));
  const depEdges = useMemo(() => edgesFromReads(depReads), [depReads]);
  const wantInit = view.tlGroup === 'initiative';
  const initiatives = useInitiativesByProject(wantInit);
  const lastMap = useRef<{ org: string; map: InitiativesByProject['map'] } | null>(null);
  const ready = wantInit && !initiatives.pending && !initiatives.failed;
  if (!wantInit) lastMap.current = null;
  else if (ready) lastMap.current = { org, map: initiatives.map };
  const held = lastMap.current?.org === org ? lastMap.current.map : null;
  const map = ready ? initiatives.map : held;
  const group: TlGroup = wantInit && !map ? 'none' : view.tlGroup;
  const groupOptions = useMemo(
    () => ({
      statusPosition: new Map((statuses.data ?? []).map((s, i) => [s.id, i])),
      initiativesOf: map ?? undefined,
    }),
    [statuses.data, map],
  );

  if (projects.length === 0) return <EmptyState title="No projects to show" />;
  return (
    <div data-testid="scoped-timeline">
      <TimelineControls
        zoom={view.zoom}
        onZoom={(zoom) => change({ ...view, zoom })}
        group={view.tlGroup}
        onGroup={(tlGroup) => change({ ...view, tlGroup })}
        cycleTeam={cycleTeam}
        onCycleTeam={(tlCycleTeam) => change({ ...view, tlCycleTeam })}
        teams={cycleTeams}
        show={view.tlShow}
        onShow={(tlShow) => change({ ...view, tlShow })}
        hasDependencyData={hasDependencyData}
        onToday={() => {
          const el = document.querySelector<HTMLElement>('[data-testid="timeline-today"]');
          el?.scrollIntoView?.({ inline: 'center', block: 'nearest' });
        }}
      />
      <ProjectTimeline
        projects={projects}
        milestones={milestones.data ?? []}
        cycles={cycles.data ?? []}
        org={org}
        today={today}
        zoom={view.zoom}
        group={group}
        show={show}
        dependencies={depEdges}
        groupOptions={groupOptions}
      />
    </div>
  );
}
