import { memo, useRef, type KeyboardEvent, type PointerEvent as ReactPointerEvent } from 'react';
import { Link } from 'react-router-dom';
import type { Issue } from '../../api/types';
import { relativeTime, fullDate, shortDate, useDisplayFormats } from '../../lib/time';
import { PersonAvatar } from '../../ui/PersonName';
import { useMyPrefs } from '../../api/queries';
import { personName } from '../../lib/prefs';
import { PriorityIcon, StatusIcon } from '../../ui/Icons';
import { LabelPill } from '../../ui/LabelPill';
import { useAllProjects } from '../projects/queries';
import { onCardClick, onCardLinkClick } from './cardLink';
import { ROW_PILLS, hiddenLabels, labelsTitle, useClippedPills } from './labelOverflow';
import { ProjectChip } from './ProjectChip';
import { DEFAULT_ROW_PROPS, cycleLabel, type CycleNames, type DisplayProp } from './displayOptions';
import styles from './issues.module.css';

function RowImpl({
  issue,
  org,
  focused,
  selected,
  selecting = false,
  onFocus,
  onToggle,
  onHandlePress,
  onHandleKey,
  show = DEFAULT_ROW_PROPS,
  cycles,
}: {
  issue: Issue;
  org: string;
  focused: boolean;
  selected: boolean;
  selecting?: boolean;
  onFocus: (id: string) => void;
  onToggle: (id: string) => void;
  /** LAUN-111: given only with sort Manual. The drag handle is then shown and starts the drag. */
  onHandlePress?: (e: ReactPointerEvent<HTMLElement>, issue: Issue) => void;
  onHandleKey?: (e: KeyboardEvent<HTMLElement>, issue: Issue) => void;
  /** LAUN-289: the properties to show. A hidden one leaves its grid cell empty, so the columns stay aligned. */
  show?: readonly DisplayProp[];
  /** LAUN-401: the cycle names for the Cycle property. */
  cycles?: CycleNames;
}) {
  const on = (p: DisplayProp) => show.includes(p);
  useDisplayFormats(); // LAUN-354: draw again when the date formats change
  const { nameDisplay } = useMyPrefs();
  const assigneeName = issue.assignee ? personName(issue.assignee, nameDisplay) : 'Unassigned';
  const reorder = !!onHandlePress;
  // LAUN-233: the pills sit in one clipped line; "+N" counts every label not shown and is outside the clip.
  const labelsRef = useRef<HTMLSpanElement>(null);
  const clipped = useClippedPills(labelsRef);
  const hidden = hiddenLabels(issue.labels, ROW_PILLS, clipped);
  const projects = useAllProjects(!!issue.projectId);
  const projectName = issue.projectId
    ? projects.data?.find((p) => p.id === issue.projectId)?.name
    : undefined;
  return (
    <li
      className={`${styles.row} ${reorder ? styles.rowDrag : ''} ${focused ? styles.focused : ''} ${selected ? styles.selected : ''}`}
      data-issue-id={issue.id}
      data-team-id={issue.team.id}
      aria-current={focused ? 'true' : undefined}
      onMouseDown={() => onFocus(issue.id)}
      onClick={onCardClick}
    >
      {reorder && (
        <button
          type="button"
          className={styles.handle}
          data-drag-handle=""
          aria-label={`Move ${issue.identifier}`}
          title="Drag to change its place, or press Up or Down"
          onPointerDown={(e) => onHandlePress(e, issue)}
          onKeyDown={(e) => onHandleKey?.(e, issue)}
          onClick={(e) => e.stopPropagation()}
          onDragStart={(e) => e.preventDefault()}
        >
          <svg width="10" height="14" viewBox="0 0 10 14" aria-hidden="true" focusable="false">
            <g fill="currentColor">
              <circle cx="2.5" cy="2.5" r="1.3" />
              <circle cx="7.5" cy="2.5" r="1.3" />
              <circle cx="2.5" cy="7" r="1.3" />
              <circle cx="7.5" cy="7" r="1.3" />
              <circle cx="2.5" cy="11.5" r="1.3" />
              <circle cx="7.5" cy="11.5" r="1.3" />
            </g>
          </svg>
        </button>
      )}
      <input
        type="checkbox"
        className={styles.check}
        checked={selected}
        onChange={() => onToggle(issue.id)}
        aria-label={`Select ${issue.identifier}`}
      />
      <span className={styles.prio} title={on('priority') ? issue.priorityLabel : undefined}>
        {on('priority') && (
          <>
            <PriorityIcon priority={issue.priority} />
            <span className="sr-only">{issue.priorityLabel}</span>
          </>
        )}
      </span>
      <span className={styles.ident}>{on('id') ? issue.identifier : ''}</span>
      <span className={styles.status} title={on('status') ? issue.state.name : undefined}>
        {on('status') && (
          <>
            <StatusIcon type={issue.state.type} color={issue.state.color} name={issue.state.name} />
            <span className="sr-only">{issue.state.name}</span>
          </>
        )}
      </span>
      <Link
        to={`/${org}/issue/${issue.identifier}`}
        className={styles.title}
        state={{ issue }}
        onClick={(e) => onCardLinkClick(e, selecting, () => onToggle(issue.id))}
      >
        <span className={styles.titleText}>{issue.title}</span>
      </Link>
      <span className={styles.labelsCell} title={labelsTitle(projectName, issue.labels)}>
        <span ref={labelsRef} className={styles.labels}>
          {on('dueDate') && issue.dueDate && (
            <span className={styles.rowExtra} data-prop="dueDate">
              Due {shortDate(issue.dueDate)}
            </span>
          )}
          {on('estimate') && issue.estimate !== null && (
            <span className={styles.rowExtra} data-prop="estimate">
              {issue.estimate} pts
            </span>
          )}
          {on('cycle') && issue.cycleId && (
            <span className={styles.rowExtra} data-prop="cycle">
              {cycleLabel(issue, cycles)}
            </span>
          )}
          {on('created') && (
            <span className={styles.rowExtra} data-prop="created">
              Created {shortDate(issue.createdAt)}
            </span>
          )}
          {on('project') && (
            <ProjectChip
              org={org}
              projectId={issue.projectId}
              selecting={selecting}
              onToggle={() => onToggle(issue.id)}
            />
          )}
          {on('labels') && issue.labels.slice(0, ROW_PILLS).map((l) => <LabelPill key={l.id} label={l} />)}
        </span>
        {on('labels') && hidden.length > 0 && (
          <span className={styles.more} title={hidden.map((l) => l.name).join(', ')}>
            +{hidden.length}
          </span>
        )}
      </span>
      <span className={styles.assignee} title={on('assignee') ? assigneeName : undefined}>
        {on('assignee') && (
          <>
            {issue.assignee ? (
              <PersonAvatar person={issue.assignee} handle />
            ) : (
              <span className={styles.noAssignee} aria-hidden="true" />
            )}
            <span className="sr-only">{assigneeName}</span>
          </>
        )}
        {on('delegate') && issue.delegate && (
          <>
            <span className={styles.delegate} title={`Delegate: ${issue.delegate.name}`} aria-hidden="true">
              <PersonAvatar person={issue.delegate} />
            </span>
            <span className="sr-only">Delegate: {issue.delegate.name}</span>
          </>
        )}
      </span>
      <time
        className={styles.updated}
        dateTime={on('updated') ? issue.updatedAt : undefined}
        title={on('updated') ? fullDate(issue.updatedAt) : undefined}
      >
        {on('updated') ? relativeTime(issue.updatedAt) : ''}
      </time>
    </li>
  );
}
export const IssueRow = memo(RowImpl);
