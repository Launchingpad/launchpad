package mcp

import (
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func planningFake(t *testing.T) *fakeAPI {
	return newFakeAPI(t, func(w http.ResponseWriter, r *http.Request, _ map[string]any) {
		p := r.URL.Path
		switch {
		case r.Method == http.MethodGet && strings.HasSuffix(p, "/teams"):
			writeJSON(w, 200, map[string]any{"items": []any{map[string]any{"id": "t1", "key": "ORB", "name": "Orbit"}}, "nextCursor": nil})
		case r.Method == http.MethodGet && strings.HasSuffix(p, "/projects"):
			writeJSON(w, 200, map[string]any{"items": []any{map[string]any{"id": projID, "name": "Launch"}}, "nextCursor": nil})
		case r.Method == http.MethodGet && strings.HasSuffix(p, "/cycles"):
			writeJSON(w, 200, map[string]any{"items": []any{map[string]any{"id": cycleID, "number": 8}}, "nextCursor": nil})
		case r.Method == http.MethodGet && strings.HasSuffix(p, "/project-labels"):
			writeJSON(w, 200, map[string]any{"items": []any{
				map[string]any{"id": "l1", "name": "Customer"}, map[string]any{"id": "l2", "name": "Internal"}}, "nextCursor": nil})
		case r.Method == http.MethodGet:
			writeJSON(w, 200, map[string]any{"id": cycleID, "number": 8})
		default:
			writeJSON(w, 200, map[string]any{"id": "x"})
		}
	})
}

func TestSaveMilestone(t *testing.T) {
	api := planningFake(t)
	s := newSession(t, ProfileFull, api)
	s.okJSON("save_milestone", map[string]any{"project": "Launch", "name": "Beta", "targetDate": "2026-12-01", "description": nil}, nil)
	s.okJSON("save_milestone", map[string]any{"id": mileID, "targetDate": nil, "name": "Beta 2"}, nil)
	var writes []seen
	for _, r := range api.requests() {
		if r.Method != http.MethodGet {
			writes = append(writes, r)
		}
	}
	if len(writes) != 2 {
		t.Fatalf("writes = %+v", writes)
	}
	if writes[0].Method != "POST" || writes[0].Path != "/api/v1/orgs/orbit/milestones" ||
		!reflect.DeepEqual(writes[0].Body, map[string]any{"projectId": projID, "name": "Beta", "targetDate": "2026-12-01"}) {
		t.Errorf("create = %+v", writes[0])
	}
	if writes[1].Method != "PATCH" || writes[1].Path != "/api/v1/orgs/orbit/milestones/"+mileID ||
		!reflect.DeepEqual(writes[1].Body, map[string]any{"name": "Beta 2", "targetDate": nil}) {
		t.Errorf("update = %+v", writes[1])
	}
	n := len(api.requests())
	for _, a := range []map[string]any{
		{"name": "x"}, {"project": "Launch"}, {"id": mileID}, {"id": mileID, "project": "Launch", "name": "x"},
	} {
		if r := s.callTool("save_milestone", a); !r.IsError {
			t.Errorf("%v accepted", a)
		}
	}
	if len(api.requests()) != n {
		t.Errorf("refused calls reached the API")
	}
}

func TestSaveCycle(t *testing.T) {
	api := planningFake(t)
	s := newSession(t, ProfileFull, api)
	s.okJSON("save_cycle", map[string]any{"id": "8", "name": "Sprint", "endsAt": "2026-12-01"}, nil)
	s.okJSON("save_cycle", map[string]any{"id": cycleID, "description": nil}, nil)
	var writes []seen
	for _, r := range api.requests() {
		if r.Method != http.MethodGet {
			writes = append(writes, r)
		}
	}
	if len(writes) != 2 || writes[0].Method != "PATCH" || writes[0].Path != "/api/v1/orgs/orbit/cycles/"+cycleID ||
		!reflect.DeepEqual(writes[0].Body, map[string]any{"name": "Sprint", "endsAt": "2026-12-01"}) ||
		!reflect.DeepEqual(writes[1].Body, map[string]any{"description": nil}) {
		t.Errorf("writes = %+v", writes)
	}
	n := len(api.requests())
	if r := s.callTool("save_cycle", map[string]any{"id": "8"}); !r.IsError {
		t.Error("an empty update was accepted")
	}
	if len(api.requests()) != n {
		t.Errorf("refused calls reached the API")
	}
	// No default team: a number needs one, an id does not.
	s.tools.team = ""
	if r := s.callTool("save_cycle", map[string]any{"id": "8", "name": "x"}); !r.IsError || !strings.Contains(r.Text, "needs team") {
		t.Errorf("result = %+v", r)
	}
	s.okJSON("save_cycle", map[string]any{"id": cycleID, "name": "x"}, nil)
}

func TestSaveIssueLabel(t *testing.T) {
	api := planningFake(t)
	s := newSession(t, ProfileFull, api)
	s.okJSON("save_issue_label", map[string]any{"name": "Bug", "color": "#ff0000"}, nil)
	s.okJSON("save_issue_label", map[string]any{"name": "Ops", "team": "Orbit", "description": "d"}, nil)
	var posts []seen
	for _, r := range api.requests() {
		if r.Method == http.MethodPost {
			posts = append(posts, r)
		}
	}
	if len(posts) != 2 || posts[0].Path != "/api/v1/orgs/orbit/labels" ||
		!reflect.DeepEqual(posts[0].Body, map[string]any{"name": "Bug", "color": "#ff0000"}) ||
		!reflect.DeepEqual(posts[1].Body, map[string]any{"name": "Ops", "team": "ORB", "description": "d"}) {
		t.Errorf("posts = %+v", posts)
	}
	if r := s.callTool("save_issue_label", map[string]any{"color": "#ff0000"}); !r.IsError {
		t.Error("a label with no name was accepted")
	}
}

func TestListProjectLabels(t *testing.T) {
	s := newSession(t, ProfileFull, planningFake(t))
	var p Page[map[string]any]
	s.okJSON("list_project_labels", map[string]any{"name": "cust"}, &p)
	if len(p.Items) != 1 || p.Items[0]["name"] != "Customer" {
		t.Errorf("items = %v", p.Items)
	}
}

// LAUN-315: the readonly profile lists exactly the ReadOnly tools, marks
// each as read-only, and no write tool can be called by any name.
func TestServer_ReadOnlyProfile(t *testing.T) {
	var want []string
	for _, tl := range catalogue() {
		if tl.ReadOnly {
			want = append(want, tl.Name)
		}
	}
	api := newFakeAPI(t, func(w http.ResponseWriter, r *http.Request, _ map[string]any) {
		writeJSON(w, 200, map[string]any{"id": "x", "items": []any{}, "nextCursor": nil})
	})
	s := newSession(t, ProfileReadOnly, api)
	if got := s.tools.Names(); !slices.Equal(got, want) || len(got) < 15 {
		t.Fatalf("tools = %v, want %v", got, want)
	}
	for _, n := range []string{"save_issue", "save_comment", "save_document", "save_project", "save_project_update", "react",
		"save_milestone", "save_cycle", "save_issue_label", "prepare_attachment_upload", "create_attachment_from_upload", "download_attachment"} {
		if slices.Contains(want, n) {
			t.Errorf("%s is in the readonly profile", n)
		}
		_, resp := s.exchange(call(1, n, writeCalls[n]))
		if e := resp["1"].Error; e == nil || !strings.Contains(e.Message, "unknown tool") {
			t.Errorf("%s: %+v", n, resp["1"])
		}
	}
	if api.total() != 0 {
		t.Errorf("a write tool reached the API")
	}
	// A reader works, with GET only; a model has no argument or tool that switches the mode.
	s.okJSON("list_teams", map[string]any{}, nil)
	for _, r := range api.requests() {
		if r.Method != http.MethodGet {
			t.Errorf("sent %s", r.Method)
		}
	}
	_, resp := s.exchange(map[string]any{"jsonrpc": "2.0", "id": 2, "method": "initialize",
		"params": map[string]any{"protocolVersion": "2025-03-26", "capabilities": map[string]any{}}})
	if !strings.Contains(string(mustJSON(t, resp["2"].Result)), "read-only profile") {
		t.Errorf("instructions do not name the profile: %+v", resp["2"])
	}
}

func TestNewTools_ReadOnlyNeedsReadOnlyClient(t *testing.T) {
	c, err := NewClient(ClientConfig{BaseURL: "http://localhost:1", Token: testToken, Org: "orbit"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := NewTools(c, "", ProfileReadOnly); err == nil {
		t.Fatal("the readonly profile accepted a client that can write")
	}
	if p, err := ParseProfile("readonly"); err != nil || p != ProfileReadOnly {
		t.Errorf("ParseProfile = %v, %v", p, err)
	}
}

func TestSaveCycle_IDForms(t *testing.T) {
	api := planningFake(t)
	s := newSession(t, ProfileFull, api)
	// A UUID with a team is refused: the id names its own team.
	if r := s.callTool("save_cycle", map[string]any{"id": cycleID, "team": "ORB", "name": "x"}); !r.IsError || !strings.Contains(r.Text, "team only applies") {
		t.Errorf("id with team: %+v", r)
	}
	// Brace, urn and unhyphenated forms are not ids: they are read as a number and refused.
	for _, id := range []string{"{" + cycleID + "}", "urn:uuid:" + cycleID, strings.ReplaceAll(cycleID, "-", "")} {
		if r := s.callTool("save_cycle", map[string]any{"id": id, "name": "x"}); !r.IsError || !strings.Contains(r.Text, "must be a number") {
			t.Errorf("%s: %+v", id, r)
		}
	}
	for _, r := range api.requests() {
		if r.Method != http.MethodGet {
			t.Errorf("a refused call wrote: %+v", r)
		}
	}
}
