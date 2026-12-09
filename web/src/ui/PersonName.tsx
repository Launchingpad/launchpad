import { useMyPrefs } from '../api/queries';
import { personName } from '../lib/prefs';
import { Avatar } from './Avatar';

/**
 * A person's name as the viewer chose to see it (LAUN-297, decisions-T65 #5): the full name (the default) or the
 * username. Text only. `fallback` shows when there is no person (a deleted user, a source such as GitLab).
 */
export function PersonName({
  person,
  fallback = '',
}: {
  person: { name?: string; username?: string } | null | undefined;
  fallback?: string;
}) {
  const { nameDisplay } = useMyPrefs();
  return <>{personName(person, nameDisplay) || fallback}</>;
}

/**
 * The avatar of a person: the initials follow the name display the viewer chose (the colour stays per username).
 * `handle` (LAUN-356) is passed to Avatar: the Terminal theme draws "@username" where there is room.
 */
export function PersonAvatar({
  person,
  handle,
}: {
  person: { name: string; username?: string };
  handle?: boolean;
}) {
  const { nameDisplay } = useMyPrefs();
  return <Avatar name={personName(person, nameDisplay) || '?'} username={person.username} handle={handle} />;
}
