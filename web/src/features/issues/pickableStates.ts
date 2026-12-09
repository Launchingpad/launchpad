import type { Team, WorkflowState } from '../../api/types';

/**
 * The states a picker offers (LAUN-283, decisions-T106 #2). A team that turned Triage off hides its
 * Triage states: the server refuses a move into one. The issue's own state stays, so the picker can show it.
 */
export function pickableStates(
  states: WorkflowState[],
  team: Pick<Team, 'triageEnabled'> | undefined,
  currentStateId?: string,
): WorkflowState[] {
  if (!team || team.triageEnabled) return states;
  return states.filter((s) => s.type !== 'triage' || s.id === currentStateId);
}
