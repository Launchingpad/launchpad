package mcp

import (
	"context"
	"fmt"
	"net/url"
	"strings"

	"github.com/google/uuid"
)

// Project templates (LAUN-278, decisions-T98 #22). list_project_templates reads
// them; save_project takes one on create. Writing a template is the web and the
// API only. The server decides what a token may see: a hidden template is an
// unknown one.

func listProjectTemplates(ctx context.Context, t *Tools, a args) (any, error) {
	q := url.Values{}
	if ref := a.str("team"); ref != "" {
		key, err := t.resolveTeam(ctx, ref)
		if err != nil {
			return nil, err
		}
		q.Set("team", key)
	}
	var all rawPage
	if err := t.c.Get(ctx, "project-templates", q, &all); err != nil {
		return nil, err
	}
	return filterPage(a, all.Items, a.str("query"), "name")
}

// resolveProjectTemplate turns a template id or name (ignoring case) into its
// id. A name held by two templates (an org one and a team one) must be given as
// an id.
func (t *Tools) resolveProjectTemplate(ctx context.Context, ref string) (string, error) {
	ref = strings.TrimSpace(ref)
	if _, err := uuid.Parse(ref); err == nil {
		return ref, nil
	}
	var all struct {
		Items []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"items"`
	}
	if err := t.c.Get(ctx, "project-templates", nil, &all); err != nil {
		return "", err
	}
	found := ""
	for _, it := range all.Items {
		if strings.EqualFold(it.Name, ref) {
			if found != "" {
				return "", fmt.Errorf("more than one project template is named %q: pass its id (list_project_templates)", ref)
			}
			found = it.ID
		}
	}
	if found == "" {
		return "", fmt.Errorf("no project template named %q (list_project_templates)", ref)
	}
	return found, nil
}
