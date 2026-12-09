package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"

	"github.com/google/uuid"
)

// Issue templates (LAUN-255, decisions-T79-issue-templates.md). A template is
// data: defaults a new issue takes. list_issue_templates reads; save_issue_template
// adds, edits or removes one (admin scope: the API refuses a lesser token); and
// save_issue takes a `template` for a create.

func issueTemplateTools() []*tool {
	return []*tool{
		{
			Name: "list_issue_templates", ReadOnly: true, run: listIssueTemplates,
			Desc: "List issue templates: the org templates and the templates of the teams you can see. A template holds defaults (description, priority, estimate, assigneeId, projectId, stateId, labelIds) " +
				"that save_issue applies to a new issue with `template`; isDefault marks the template a team's web dialog starts from. Read-only.",
			Params: []param{
				{Name: "team", Type: "string", Desc: "team key, name or id: only the org templates and this team's"},
				{Name: "query", Type: "string", Desc: "substring of the template name"},
				pLimit, pCursor,
			},
		},
		{
			Name: "save_issue_template", run: saveIssueTemplate,
			Desc: "Create an issue template (no id), edit one (id), or delete one (id with remove: true). Needs an admin token. " +
				"No team makes an org template (no state, no team label, never the default); team makes a team template. " +
				"On an edit, absent fields stay and null clears; labels replaces the set. remove: true takes only id.",
			Params: []param{
				{Name: "id", Type: "string", Desc: "template id to edit or remove; omit to create"},
				{Name: "remove", Type: "boolean", Desc: "delete the template named by id (default false); no other argument"},
				{Name: "team", Type: "string", Desc: "team key, name or id, create only; omit for an org template"},
				{Name: "name", Type: "string", Desc: "required to create; unique in its scope"},
				{Name: "title", Type: "string", Desc: "the title the web dialog starts with (the server never takes a title from a template)"},
				{Name: "description", Type: "string", Desc: "markdown, at most 20000 characters"},
				{Name: "priority", Type: "integer", Nullable: true, Desc: "0 none, 1 urgent, 2 high, 3 medium, 4 low"},
				{Name: "estimate", Type: "integer", Nullable: true, Desc: "points, 0-1000"},
				{Name: "assignee", Type: "string", Nullable: true, Desc: "username, display name or email"},
				{Name: "project", Type: "string", Nullable: true, Desc: "project name or id"},
				{Name: "state", Type: "string", Nullable: true, Desc: "state name or id of the template's team (team templates only)"},
				{Name: "labels", Type: "array", Desc: "label names or ids; REPLACES the set ([] clears). Org templates take org labels only"},
				{Name: "isDefault", Type: "boolean", Desc: "make it the team's default template (team templates only)"},
				{Name: "subTemplates", Type: "array", Desc: "templates (names or ids) whose issues save_issue makes as sub-issues when it creates from this template with subIssues: true; REPLACES the list in order ([] clears). Org templates or this team's, each with a title, one level, at most 10"},
			},
		},
	}
}

func listIssueTemplates(ctx context.Context, t *Tools, a args) (any, error) {
	q := url.Values{}
	if ref := a.str("team"); ref != "" {
		key, err := t.resolveTeam(ctx, ref)
		if err != nil {
			return nil, err
		}
		q.Set("team", key)
	}
	var all rawPage
	if err := t.c.Get(ctx, "issue-templates", q, &all); err != nil {
		return nil, err
	}
	return filterPage(a, all.Items, a.str("query"), "name")
}

type templateRow struct {
	ID      string  `json:"id"`
	Name    string  `json:"name"`
	TeamKey *string `json:"teamKey"`
}

// resolveTemplate turns a template id or name into its row. A name that is in
// both the org and the team means the team's.
func (t *Tools) resolveTemplate(ctx context.Context, teamKey, ref string) (templateRow, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return templateRow{}, fmt.Errorf("empty template")
	}
	q := url.Values{}
	if teamKey != "" {
		q.Set("team", teamKey)
	}
	var page Page[templateRow]
	if err := t.c.Get(ctx, "issue-templates", q, &page); err != nil {
		return templateRow{}, err
	}
	var found *templateRow
	for i, r := range page.Items {
		if strings.EqualFold(r.ID, ref) {
			return r, nil
		}
		if strings.EqualFold(r.Name, ref) && (found == nil || (r.TeamKey != nil && found.TeamKey == nil)) {
			found = &page.Items[i]
		}
	}
	if found == nil {
		return templateRow{}, fmt.Errorf("unknown template %q (see list_issue_templates)", ref)
	}
	return *found, nil
}

// resolveUserID turns a username, email or display name into the member's id.
func (t *Tools) resolveUserID(ctx context.Context, ref string) (string, error) {
	name, err := t.resolveUser(ctx, ref)
	if err != nil {
		return "", err
	}
	if strings.EqualFold(name, "me") || name == "none" {
		return "", fmt.Errorf("assignee: name a member (username, name or email), not %q", ref)
	}
	users, err := t.userList(ctx, false)
	if err != nil {
		return "", err
	}
	for _, u := range users {
		if strings.EqualFold(u.Username, name) && u.ID != "" {
			return u.ID, nil
		}
	}
	return "", fmt.Errorf("assignee %q is not a member of this org", ref)
}

// resolveStateID turns a state id or name of the team into the id.
func (t *Tools) resolveStateID(ctx context.Context, teamKey, ref string) (string, error) {
	ref = strings.TrimSpace(ref)
	p, err := orgPath("teams", teamKey, "states")
	if err != nil {
		return "", err
	}
	var page Page[struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}]
	if err := t.c.Get(ctx, p, nil, &page); err != nil {
		return "", err
	}
	for _, s := range page.Items {
		if strings.EqualFold(s.ID, ref) || strings.EqualFold(s.Name, ref) {
			return s.ID, nil
		}
	}
	return "", fmt.Errorf("unknown state %q in team %s", ref, teamKey)
}

// resolveLabelIDs turns label ids or names into ids: the org labels, plus the
// labels of teamKey when it is set. A name in both means the team's.
func (t *Tools) resolveLabelIDs(ctx context.Context, teamKey string, refs []string) ([]string, error) {
	out := make([]string, 0, len(refs))
	if len(refs) == 0 {
		return out, nil
	}
	q := url.Values{}
	if teamKey != "" {
		q.Set("team", teamKey)
	}
	var page Page[struct {
		ID     string  `json:"id"`
		Name   string  `json:"name"`
		TeamID *string `json:"teamId"`
	}]
	if err := t.c.Get(ctx, "labels", q, &page); err != nil {
		return nil, err
	}
	for _, ref := range refs {
		ref = strings.TrimSpace(ref)
		id := ""
		for _, l := range page.Items {
			if teamKey == "" && l.TeamID != nil {
				continue // an org template takes org labels only
			}
			if _, err := uuid.Parse(ref); err == nil && strings.EqualFold(l.ID, ref) {
				id = l.ID
				break
			}
			if strings.EqualFold(l.Name, ref) && (id == "" || l.TeamID != nil) {
				id = l.ID
			}
		}
		if id == "" {
			return nil, fmt.Errorf("unknown label %q", ref)
		}
		out = append(out, id)
	}
	return out, nil
}

func saveIssueTemplate(ctx context.Context, t *Tools, a args) (any, error) {
	id := a.str("id")
	if a.boolean("remove") {
		if id == "" {
			return nil, fmt.Errorf("remove needs the id of the template")
		}
		for _, k := range []string{"team", "name", "title", "description", "priority", "estimate", "assignee", "project", "state", "labels", "isDefault", "subTemplates"} {
			if a.has(k) {
				return nil, fmt.Errorf("remove: true takes only id, not %q", k)
			}
		}
		p, err := orgPath("issue-templates", id)
		if err != nil {
			return nil, err
		}
		if err := t.c.Delete(ctx, p); err != nil {
			return nil, err
		}
		return map[string]any{"id": id, "removed": true}, nil
	}
	creating := id == ""
	body := map[string]any{}
	teamKey := ""
	var path string
	if creating {
		if !a.set("name") {
			return nil, fmt.Errorf("argument \"name\" is required to create a template")
		}
		if a.set("team") {
			key, err := t.resolveTeam(ctx, a.str("team"))
			if err != nil {
				return nil, err
			}
			teamKey = key
			body["team"] = key
		}
	} else {
		if a.has("team") {
			return nil, fmt.Errorf("the scope of a template cannot change: delete it and make a new one")
		}
		p, err := orgPath("issue-templates", id)
		if err != nil {
			return nil, err
		}
		path = p
		if a.has("state") || a.has("labels") || a.has("subTemplates") {
			var head templateRow
			if err := t.c.Get(ctx, path, nil, &head); err != nil {
				return nil, err
			}
			if head.TeamKey != nil {
				teamKey = *head.TeamKey
			}
		}
	}
	for _, f := range []string{"name", "title", "description", "priority", "estimate", "isDefault"} {
		if a.has(f) && !(creating && a.isNull(f)) {
			body[f] = a.raw(f)
		}
	}
	if a.set("assignee") {
		uid, err := t.resolveUserID(ctx, a.str("assignee"))
		if err != nil {
			return nil, err
		}
		body["assigneeId"] = uid
	} else if a.isNull("assignee") && !creating {
		body["assigneeId"] = nil
	}
	if a.set("project") {
		pid, err := t.resolveProject(ctx, a.str("project"))
		if err != nil {
			return nil, err
		}
		body["projectId"] = pid
	} else if a.isNull("project") && !creating {
		body["projectId"] = nil
	}
	if a.set("state") {
		if teamKey == "" {
			return nil, fmt.Errorf("an org template has no state: states belong to one team")
		}
		sid, err := t.resolveStateID(ctx, teamKey, a.str("state"))
		if err != nil {
			return nil, err
		}
		body["stateId"] = sid
	} else if a.isNull("state") && !creating {
		body["stateId"] = nil
	}
	if a.has("labels") {
		ids, err := t.resolveLabelIDs(ctx, teamKey, a.list("labels"))
		if err != nil {
			return nil, err
		}
		body["labelIds"] = ids
	}
	if a.has("subTemplates") {
		ids := []string{}
		for _, ref := range a.list("subTemplates") {
			row, err := t.resolveTemplate(ctx, teamKey, ref)
			if err != nil {
				return nil, err
			}
			ids = append(ids, row.ID)
		}
		body["subTemplateIds"] = ids
	}
	var out json.RawMessage
	if creating {
		err := t.c.Post(ctx, "issue-templates", body, &out)
		return out, err
	}
	err := t.c.Patch(ctx, path, body, &out)
	return out, err
}
