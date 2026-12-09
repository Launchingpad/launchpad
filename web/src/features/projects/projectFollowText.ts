import type { ProjectFollowInput } from '../../api/types';

/** The four choices of a project follow, in the order the server lists them (LAUN-277). Fixed text only. */
export const FOLLOW_CHOICES: { key: keyof ProjectFollowInput; label: string; hint: string }[] = [
  { key: 'newIssues', label: 'New issues', hint: 'An issue is created in the project or moved into it.' },
  { key: 'closedIssues', label: 'Completed or canceled issues', hint: 'An issue of the project is closed.' },
  { key: 'updates', label: 'Project updates', hint: 'Someone posts a project update.' },
  { key: 'descriptionChanges', label: 'Description changes', hint: 'The project description changes.' },
];

/** The fixed text for a failed save. */
export function followErrorText(): string {
  return 'Could not save. Try again.';
}
