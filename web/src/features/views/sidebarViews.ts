import type { SavedView } from '../../api/types';

/** The sidebar lists the caller's own personal views first, then the workspace views: 15 in all (decisions-T58 #12). */
export function sidebarViews(items: SavedView[] | undefined, userId: string, max = 15): SavedView[] {
  if (!items) return [];
  const mine = items.filter((v) => v.scope === 'personal' && v.ownerId === userId);
  const shared = items.filter((v) => v.scope === 'workspace');
  return [...mine, ...shared].slice(0, max);
}
