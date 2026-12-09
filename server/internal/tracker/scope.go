package tracker

import (
	"fmt"

	"devops/internal/auth"
)

// Team scope helpers (T20 #15). The scope predicate lives in the SQL
// statement that finds the row (#11) and is ALWAYS emitted, for every caller:
// an org admin and a member with access to all teams bind all_teams = true, so
// the OR is satisfied and the text is the same. Only the arguments differ.
//
// These two functions are the only place the SQL text of a hand-written query
// lives. A sqlc query carries the same text with sqlc.arg(all_teams) and
// sqlc.arg(team_ids).

// argFunc binds a value to the next positional parameter of a hand-written
// query and returns its placeholder ("$3").
type argFunc func(v any) string

// teamScope returns the condition "the team in col is visible to org". It adds
// the two arguments (all_teams, team_ids) and never returns an empty clause.
func teamScope(org *auth.Org, col string, arg argFunc) string {
	all, ids := org.Access.Args()
	return fmt.Sprintf("(%s::bool OR %s = ANY(%s::uuid[]))", arg(all), col, arg(ids))
}

// projectScope returns the condition "the project aliased as p is visible to
// org" (T20 #36): the caller sees one of its teams, or it has none (an org-level
// project). It adds the two arguments.
func projectScope(org *auth.Org, p string, arg argFunc) string {
	all, ids := org.Access.Args()
	a, t := arg(all), arg(ids)
	return fmt.Sprintf(`/* scope: project */ (%[1]s::bool
		OR NOT EXISTS (SELECT 1 FROM project_teams pst WHERE pst.org_id = %[3]s.org_id AND pst.project_id = %[3]s.id)
		OR EXISTS (SELECT 1 FROM project_teams pst WHERE pst.org_id = %[3]s.org_id AND pst.project_id = %[3]s.id
			AND pst.team_id = ANY(%[2]s::uuid[])))`, a, t, p)
}

// initiativeScope returns the condition "the initiative aliased as i is visible
// to org" (decisions-T99 #12): it has no lead team (org-level), or the caller
// sees the lead team. It adds the two arguments and is never empty.
func initiativeScope(org *auth.Org, i string, arg argFunc) string {
	all, ids := org.Access.Args()
	a, t := arg(all), arg(ids)
	return fmt.Sprintf(`/* scope: team */ (%[3]s.team_id IS NULL OR %[1]s::bool OR %[3]s.team_id = ANY(%[2]s::uuid[]))`, a, t, i)
}

// documentScope returns the condition "the document aliased as d is visible to
// org" (decisions-T100 #5): a document with no parent is org-level (T20 #7,
// #38); a project parent follows the project (projectScope); a team parent is
// that team; an initiative parent follows the initiative (visible with no lead
// team or when the lead team is visible, LAUN-382); an issue or a cycle parent is the team of that issue or cycle,
// read live.
func documentScope(org *auth.Org, d string, arg argFunc) string {
	all, ids := org.Access.Args()
	a, t := arg(all), arg(ids)
	return fmt.Sprintf(`/* scope: project */ ((%[1]s.project_id IS NULL AND %[1]s.team_id IS NULL AND %[1]s.issue_id IS NULL AND %[1]s.cycle_id IS NULL AND %[1]s.initiative_id IS NULL)
		OR (%[1]s.project_id IS NOT NULL AND EXISTS (SELECT 1 FROM projects dp WHERE dp.org_id = %[1]s.org_id AND dp.id = %[1]s.project_id
			AND (%[2]s::bool
			OR NOT EXISTS (SELECT 1 FROM project_teams pst WHERE pst.org_id = dp.org_id AND pst.project_id = dp.id)
			OR EXISTS (SELECT 1 FROM project_teams pst WHERE pst.org_id = dp.org_id AND pst.project_id = dp.id
				AND pst.team_id = ANY(%[3]s::uuid[])))))
		OR (%[1]s.team_id IS NOT NULL AND (%[2]s::bool OR %[1]s.team_id = ANY(%[3]s::uuid[])))
		OR (%[1]s.issue_id IS NOT NULL AND EXISTS (SELECT 1 FROM issues di WHERE di.org_id = %[1]s.org_id AND di.id = %[1]s.issue_id
			AND (%[2]s::bool OR di.team_id = ANY(%[3]s::uuid[]))))
		OR (%[1]s.cycle_id IS NOT NULL AND EXISTS (SELECT 1 FROM cycles dc WHERE dc.org_id = %[1]s.org_id AND dc.id = %[1]s.cycle_id
			AND (%[2]s::bool OR dc.team_id = ANY(%[3]s::uuid[]))))
		OR (%[1]s.initiative_id IS NOT NULL AND EXISTS (SELECT 1 FROM initiatives dn WHERE dn.org_id = %[1]s.org_id AND dn.id = %[1]s.initiative_id
			AND (dn.team_id IS NULL OR %[2]s::bool OR dn.team_id = ANY(%[3]s::uuid[])))))`, d, a, t)
}
