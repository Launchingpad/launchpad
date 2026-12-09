package tracker_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"

	"devops/internal/auth"
	"devops/internal/httpx"
	"devops/internal/tracker"
)

// LAUN-380 (decisions-T142): a template made from a project copies only what
// the caller sees.
func TestSaveProjectAsTemplate(t *testing.T) {
	e := newCycEnv(t)
	ctx := context.Background()
	tb, err := tracker.CreateTeamTx(ctx, e.q, e.org.ID, "BBB", "Team B", "")
	if err != nil {
		t.Fatal(err)
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	pr, err := e.svc.CreateProject(ctx, e.org, e.chen, tracker.CreateProjectInput{Name: "Src", Description: "d", Content: "c", Emoji: "🚀",
		Teams: []string{"ORB", "BBB"}, StartDate: "2026-11-01", TargetDate: "2026-12-01"})
	must(err)
	ms, err := e.svc.CreateMilestone(ctx, e.org, e.chen, tracker.CreateMilestoneInput{ProjectID: &pr.ID, Name: "M1", TargetDate: "2026-11-11"})
	must(err)
	two := 2
	a, err := e.svc.CreateIssue(ctx, e.org, e.chen, tracker.CreateIssueInput{Team: "ORB", Title: "Visible parent", Priority: &two, ProjectID: &pr.ID, MilestoneID: &ms.ID, DueDate: "2026-11-06"})
	must(err)
	_, err = e.svc.CreateIssue(ctx, e.org, e.chen, tracker.CreateIssueInput{Team: "ORB", Title: "Visible child", ProjectID: &pr.ID, Parent: a.Identifier})
	must(err)
	_, err = e.svc.CreateIssue(ctx, e.org, e.chen, tracker.CreateIssueInput{Team: "BBB", Title: "Hidden work", ProjectID: &pr.ID})
	must(err)
	done, err := e.svc.CreateIssue(ctx, e.org, e.chen, tracker.CreateIssueInput{Team: "ORB", Title: "Finished", ProjectID: &pr.ID})
	must(err)
	e.exec(`UPDATE issues SET state_id = (SELECT id FROM workflow_states WHERE team_id = $1 AND type = 'completed' LIMIT 1) WHERE id = $2`, e.team.ID, done.ID)

	// An admin sees everything open.
	full, err := e.svc.SaveProjectAsTemplate(ctx, e.org, e.chen, pr.ID, tracker.SaveProjectAsTemplateInput{Name: "Full"})
	must(err)
	if full.Description != "d" || full.Content != "c" || full.Emoji == nil || len(full.TeamIDs) != 2 || len(full.Milestones) != 1 ||
		full.StartOffsetDays == nil || *full.StartOffsetDays != 0 || full.TargetOffsetDays == nil || *full.TargetOffsetDays != 30 ||
		full.Milestones[0].TargetOffsetDays == nil || *full.Milestones[0].TargetOffsetDays != 10 {
		t.Fatalf("full %+v", full)
	}
	if len(full.Issues) != 2 {
		t.Fatalf("issues %+v", full.Issues)
	}
	var parent *tracker.ProjectTemplateIssue
	for i := range full.Issues {
		if full.Issues[i].Title == "Visible parent" {
			parent = &full.Issues[i]
		}
	}
	if parent == nil || parent.Priority == nil || *parent.Priority != 2 || parent.MilestoneIndex == nil || *parent.MilestoneIndex != 0 ||
		parent.DueOffsetDays == nil || *parent.DueOffsetDays != 5 || len(parent.SubIssues) != 1 || parent.SubIssues[0].Title != "Visible child" {
		t.Fatalf("parent %+v", parent)
	}

	// A member who sees only ORB: no BBB team and no BBB issue in the template.
	restricted := *e.org
	restricted.Role, restricted.Access = "admin", auth.NewTeamAccess("member", "selected", []uuid.UUID{e.team.ID})
	part, err := e.svc.SaveProjectAsTemplate(ctx, &restricted, e.chen, pr.ID, tracker.SaveProjectAsTemplateInput{Name: "Part"})
	must(err)
	raw, _ := json.Marshal(part)
	if len(part.TeamIDs) != 1 || part.TeamIDs[0] != e.team.ID || strings.Contains(string(raw), tb.ID.String()) || strings.Contains(string(raw), "Hidden work") {
		t.Fatalf("restricted template %s", raw)
	}
	// The restricted caller sees the new template; it names no hidden team.
	if _, err := e.svc.GetProjectTemplate(ctx, &restricted, part.ID); err != nil {
		t.Fatal(err)
	}
	// A project only a hidden team holds is 404.
	hid, err := e.svc.CreateProject(ctx, e.org, e.chen, tracker.CreateProjectInput{Name: "Hid", Teams: []string{"BBB"}})
	must(err)
	_, err = e.svc.SaveProjectAsTemplate(ctx, &restricted, e.chen, hid.ID, tracker.SaveProjectAsTemplateInput{Name: "No"})
	var he *httpx.Error
	if err == nil || !errors.As(err, &he) || he.Status != http.StatusNotFound {
		t.Fatalf("hidden project: %v", err)
	}
	// The name is required and unique like any template.
	if _, err := e.svc.SaveProjectAsTemplate(ctx, e.org, e.chen, pr.ID, tracker.SaveProjectAsTemplateInput{Name: " "}); err == nil {
		t.Fatal("empty name accepted")
	}
	if _, err := e.svc.SaveProjectAsTemplate(ctx, e.org, e.chen, pr.ID, tracker.SaveProjectAsTemplateInput{Name: "full"}); err == nil {
		t.Fatal("duplicate name accepted")
	}
}

// A template holds at most 20 milestones and 100 issues: the copy keeps the first ones.
func TestSaveProjectAsTemplate_Caps(t *testing.T) {
	e := newCycEnv(t)
	ctx := context.Background()
	pr, err := e.svc.CreateProject(ctx, e.org, e.chen, tracker.CreateProjectInput{Name: "Big", Teams: []string{"ORB"}})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 21; i++ {
		if _, err := e.svc.CreateMilestone(ctx, e.org, e.chen, tracker.CreateMilestoneInput{ProjectID: &pr.ID, Name: fmt.Sprintf("M%d", i)}); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 101; i++ {
		if _, err := e.svc.CreateIssue(ctx, e.org, e.chen, tracker.CreateIssueInput{Team: "ORB", Title: fmt.Sprintf("I%d", i), ProjectID: &pr.ID}); err != nil {
			t.Fatal(err)
		}
	}
	tp, err := e.svc.SaveProjectAsTemplate(ctx, e.org, e.chen, pr.ID, tracker.SaveProjectAsTemplateInput{Name: "Big"})
	if err != nil {
		t.Fatal(err)
	}
	if len(tp.Milestones) != 20 || len(tp.Issues) != 100 {
		t.Fatalf("milestones %d, issues %d", len(tp.Milestones), len(tp.Issues))
	}
}
