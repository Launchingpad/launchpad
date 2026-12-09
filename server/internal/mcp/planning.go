package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/google/uuid"
)

// planningTools are the tools LAUN-315 added (decisions-T64): milestones,
// cycles, issue labels and project labels. Each calls one existing REST
// route, so the server's scope and team-access checks apply unchanged. The
// admin-only routes (the project label catalogue, cycle complete and delete,
// git workflow) get no write tool: an agent cannot hold the admin scope.
func planningTools() []*tool {
	return []*tool{
		{
			Name: "save_milestone", run: saveMilestone,
			Desc: "Create a milestone in a project (no id) or update one (id). On update, absent fields are left alone and null clears description and targetDate.",
			Params: []param{
				{Name: "id", Type: "string", Desc: "milestone id to update; omit to create"},
				{Name: "project", Type: "string", Desc: "project name or id; required to create, not allowed on an update (a milestone cannot move)"},
				{Name: "name", Type: "string", Desc: "required to create"},
				{Name: "description", Type: "string", Nullable: true, Desc: "markdown"},
				{Name: "targetDate", Type: "string", Nullable: true, Desc: "YYYY-MM-DD"},
				{Name: "sortOrder", Type: "number", Desc: "position among the project's milestones"},
			},
		},
		{
			Name: "save_cycle", run: saveCycle,
			Desc: "Update a cycle's name, description or dates. It cannot create a cycle (the cycle job does) and cannot complete or delete one (admin only). " +
				"startsAt only before the cycle starts; endsAt only before it ends.",
			Params: []param{
				{Name: "id", Type: "string", Required: true, Desc: "cycle id, cycle number, or `active`; a number or `active` is read in the team"},
				{Name: "team", Type: "string", Desc: "team key, name or id for a number or `active` (default LAUNCHPAD_TEAM); an error with a cycle id"},
				{Name: "name", Type: "string", Nullable: true, Desc: "null resets the default name"},
				{Name: "description", Type: "string", Nullable: true, Desc: "markdown"},
				{Name: "startsAt", Type: "string", Desc: "RFC 3339 time or YYYY-MM-DD team day"},
				{Name: "endsAt", Type: "string", Desc: "RFC 3339 time or YYYY-MM-DD team day"},
			},
		},
		{
			Name: "save_issue_label", run: saveIssueLabel,
			Desc: "Create an issue label: org-wide, or a team label with team. A label cannot be edited or deleted here. Use list_issue_labels first: a name already used in the same scope is a conflict.",
			Params: []param{
				{Name: "name", Type: "string", Required: true, Desc: "1-100 characters, no commas"},
				{Name: "color", Type: "string", Desc: "#rrggbb (default #95a2b3)"},
				{Name: "description", Type: "string", Desc: "what the label means"},
				{Name: "team", Type: "string", Desc: "team key, name or id: makes a team label; omit for an org-wide label"},
			},
		},
		{
			Name: "list_project_labels", ReadOnly: true, run: listProjectLabels,
			Desc: "List the org's project labels (name, color, optional group parentId). The label set is managed by org admins in Settings; use the names in save_project labels.",
			Params: []param{
				{Name: "name", Type: "string", Desc: "substring of the label name"},
				pLimit, pCursor,
			},
		},
	}
}

func saveMilestone(ctx context.Context, t *Tools, a args) (any, error) {
	body := map[string]any{}
	for _, f := range []string{"name", "description", "targetDate", "sortOrder"} {
		if a.has(f) {
			body[f] = a.raw(f)
		}
	}
	var out json.RawMessage
	if id := strings.TrimSpace(a.str("id")); id != "" {
		if a.set("project") {
			return nil, fmt.Errorf("a milestone cannot move: project only applies to a create")
		}
		if len(body) == 0 {
			return nil, fmt.Errorf("nothing to update: give name, description, targetDate or sortOrder")
		}
		p, err := orgPath("milestones", id)
		if err != nil {
			return nil, err
		}
		err = t.c.Patch(ctx, p, body, &out)
		return out, err
	}
	if !a.set("project") || !a.set("name") {
		return nil, fmt.Errorf("arguments \"project\" and \"name\" are required to create a milestone")
	}
	for _, f := range []string{"description", "targetDate"} {
		if a.isNull(f) {
			delete(body, f)
		}
	}
	pid, err := t.resolveProject(ctx, a.str("project"))
	if err != nil {
		return nil, err
	}
	body["projectId"] = pid
	err = t.c.Post(ctx, "milestones", body, &out)
	return out, err
}

func saveCycle(ctx context.Context, t *Tools, a args) (any, error) {
	body := map[string]any{}
	for _, f := range []string{"name", "description", "startsAt", "endsAt"} {
		if a.has(f) {
			body[f] = a.raw(f)
		}
	}
	if len(body) == 0 {
		return nil, fmt.Errorf("nothing to update: give name, description, startsAt or endsAt")
	}
	id := strings.TrimSpace(a.str("id"))
	if isCanonicalUUID(id) {
		if a.set("team") {
			return nil, fmt.Errorf("team only applies to a cycle number or `active`; a cycle id names its own team")
		}
	} else { // a number or `active`: read the team's cycle
		if n, err := strconv.Atoi(id); !(err == nil && n >= 1) && !strings.EqualFold(id, "active") {
			return nil, fmt.Errorf("cycle must be a number, `active`, or a cycle id (36 characters with hyphens)")
		}
		if !a.set("team") && t.team == "" {
			return nil, fmt.Errorf("a cycle number or `active` needs team (or LAUNCHPAD_TEAM)")
		}
		team, err := t.teamOr(ctx, a, "team")
		if err != nil {
			return nil, err
		}
		if id, err = t.resolveCycle(ctx, team, id); err != nil {
			return nil, err
		}
	}
	p, err := orgPath("cycles", id)
	if err != nil {
		return nil, err
	}
	var out json.RawMessage
	err = t.c.Patch(ctx, p, body, &out)
	return out, err
}

// isCanonicalUUID accepts only the 36-character hyphenated form: uuid.Parse
// also takes braces, urn: and unhyphenated forms, which are not cycle ids.
func isCanonicalUUID(s string) bool {
	if len(s) != 36 {
		return false
	}
	_, err := uuid.Parse(s)
	return err == nil
}

func saveIssueLabel(ctx context.Context, t *Tools, a args) (any, error) {
	body := map[string]any{"name": a.raw("name")}
	for _, f := range []string{"color", "description"} {
		if a.has(f) {
			body[f] = a.raw(f)
		}
	}
	if a.set("team") {
		key, err := t.resolveTeam(ctx, a.str("team"))
		if err != nil {
			return nil, err
		}
		body["team"] = key
	}
	var out json.RawMessage
	err := t.c.Post(ctx, "labels", body, &out)
	return out, err
}

func listProjectLabels(ctx context.Context, t *Tools, a args) (any, error) {
	return listFiltered(ctx, t, a, "project-labels", a.str("name"), "name")
}
