package tracker

import (
	"context"
	"testing"

	"github.com/google/uuid"
)

// LAUN-282: the pure parts of the triage engine. planTriage is called with no
// database: every case here stops before a query (an assignee, project or
// label check that needs one is covered by the integration tests).

func rule(name string, m TriageMatch, s TriageSet) TriageRule {
	if m.LabelIDs == nil {
		m.LabelIDs = []uuid.UUID{}
	}
	if m.Priorities == nil {
		m.Priorities = []int{}
	}
	if s.AddLabelIDs == nil {
		s.AddLabelIDs = []uuid.UUID{}
	}
	return TriageRule{ID: uuid.New(), Name: name, Enabled: true, Match: m, Set: s}
}

func prio(n int) *int { return &n }

func TestTriageMatch_AnyOfLabelsAndPriorities(t *testing.T) {
	a, b, c := uuid.New(), uuid.New(), uuid.New()
	m := TriageMatch{LabelIDs: []uuid.UUID{a, b}, Priorities: []int{1, 2}}
	for name, tc := range map[string]struct {
		f    triageFacts
		want bool
	}{
		"one of the labels and a priority": {triageFacts{labelIDs: []uuid.UUID{b, c}, priority: 2}, true},
		"no listed label":                  {triageFacts{labelIDs: []uuid.UUID{c}, priority: 1}, false},
		"no label at all":                  {triageFacts{priority: 1}, false},
		"wrong priority":                   {triageFacts{labelIDs: []uuid.UUID{a}, priority: 3}, false},
	} {
		if got := m.matches(tc.f); got != tc.want {
			t.Errorf("%s: matches = %v, want %v", name, got, tc.want)
		}
	}
	if !(TriageMatch{}).matches(triageFacts{priority: 4}) {
		t.Error("a rule with no condition must match")
	}
	u := uuid.New()
	if (TriageMatch{Unassigned: true}).matches(triageFacts{assigneeID: &u}) {
		t.Error("unassigned matched an assigned issue")
	}
	p1, p2 := uuid.New(), uuid.New()
	if (TriageMatch{ProjectID: &p1}).matches(triageFacts{projectID: &p2}) || (TriageMatch{ProjectID: &p1}).matches(triageFacts{}) {
		t.Error("project condition matched the wrong project")
	}
}

func TestPlanTriage_FirstMatchWinsAndSkips(t *testing.T) {
	ctx := context.Background()
	org, team := uuid.New(), uuid.New()
	disabled := rule("off", TriageMatch{}, TriageSet{Priority: prio(4)})
	disabled.Enabled = false
	noAction := rule("none", TriageMatch{}, TriageSet{}) // lost its action: must not shadow the next rule
	first := rule("first", TriageMatch{Priorities: []int{1}}, TriageSet{Priority: prio(2)})
	second := rule("second", TriageMatch{}, TriageSet{Priority: prio(3)})
	rules := []TriageRule{disabled, noAction, first, second}

	p, err := planTriage(ctx, nil, org, team, rules, TriageRulesFirst, triageFacts{priority: 1})
	if err != nil || p == nil || p.rule.Name != "first" || p.priority == nil || *p.priority != 2 {
		t.Fatalf("urgent: %+v %v, want rule first", p, err)
	}
	p, err = planTriage(ctx, nil, org, team, rules, TriageRulesFirst, triageFacts{priority: 3})
	if err != nil || p == nil || p.rule.Name != "second" || p.priority != nil {
		t.Fatalf("priority already 3: %+v %v, want rule second with no change", p, err)
	}
	p, err = planTriage(ctx, nil, org, team, []TriageRule{first}, TriageRulesFirst, triageFacts{priority: 4})
	if err != nil || p != nil {
		t.Fatalf("no match: %+v %v", p, err)
	}

	// milestone_set: a project action is skipped when the issue has a milestone.
	pj, ms := uuid.New(), uuid.New()
	proj := rule("proj", TriageMatch{}, TriageSet{ProjectID: &pj})
	p, err = planTriage(ctx, nil, org, team, []TriageRule{proj}, TriageRulesFirst, triageFacts{milestoneID: &ms})
	if err != nil || p == nil || p.project != nil || len(p.skipped) != 1 || p.skipped[0] != (TriageSkip{"project", "milestone_set"}) {
		t.Fatalf("milestone: %+v %v", p, err)
	}
	// set_by_caller and already_set (a re-entry fills only empty fields).
	other := uuid.New()
	all := rule("all", TriageMatch{}, TriageSet{AssigneeID: &pj, ProjectID: &pj, Priority: prio(1)})
	p, err = planTriage(ctx, nil, org, team, []TriageRule{all}, TriageRulesFirst, triageFacts{assigneeID: &other, projectID: &other, priority: 3,
		byCallerAssignee: true, fillOnly: true})
	if err != nil || p == nil || len(p.changes()) != 0 {
		t.Fatalf("filled something that was set: %+v %v", p, err)
	}
	want := []TriageSkip{{"assignee", "set_by_caller"}, {"priority", "already_set"}, {"project", "already_set"}}
	if len(p.skipped) != 3 || p.skipped[0] != want[0] || p.skipped[1] != want[1] || p.skipped[2] != want[2] {
		t.Fatalf("skipped = %+v, want %+v", p.skipped, want)
	}
}

func TestBadNameRune(t *testing.T) {
	for _, r := range []rune{'\n', '\t', 0x202E, 0x200B, 0x2028, 0x2029, 0x0000} {
		if !badNameRune(r) {
			t.Errorf("%U passed", r)
		}
	}
	for _, r := range []rune{'a', ' ', 'é', '日', '-'} {
		if badNameRune(r) {
			t.Errorf("%U refused", r)
		}
	}
}

// LAUN-390: mode all runs every matching rule; the first rule to set a field
// keeps it; conditions read the issue as it entered.
func TestPlanTriage_AllMode(t *testing.T) {
	ctx := context.Background()
	org, team := uuid.New(), uuid.New()
	a := rule("a", TriageMatch{Priorities: []int{0}}, TriageSet{Priority: prio(2)})
	b := rule("b", TriageMatch{Priorities: []int{0}}, TriageSet{Priority: prio(3)})
	c := rule("c", TriageMatch{Priorities: []int{0}}, TriageSet{Priority: prio(2)}) // same value as a: no change, no skip
	miss := rule("miss", TriageMatch{Priorities: []int{4}}, TriageSet{Priority: prio(1)})
	p, err := planTriage(ctx, nil, org, team, []TriageRule{a, miss, b, c}, TriageRulesAll, triageFacts{priority: 0})
	if err != nil || p == nil || len(p.parts) != 3 {
		t.Fatalf("all: %+v %v, want 3 parts", p, err)
	}
	if p.rule.Name != "a" || p.priority == nil || *p.priority != 2 {
		t.Fatalf("merged priority = %v rule %s, want 2 from a", p.priority, p.rule.Name)
	}
	if len(p.parts[1].skipped) != 1 || p.parts[1].skipped[0] != (TriageSkip{"priority", TriageSkipEarlier}) {
		t.Fatalf("b skipped = %+v, want earlier_rule", p.parts[1].skipped)
	}
	if ids := p.firedIDs(); len(ids) != 1 || ids[0] != a.ID {
		t.Fatalf("fired = %v, want only a", ids)
	}
	// Mode first stops after one rule.
	p, err = planTriage(ctx, nil, org, team, []TriageRule{a, b}, TriageRulesFirst, triageFacts{priority: 0})
	if err != nil || p == nil || len(p.parts) != 1 {
		t.Fatalf("first: %+v %v", p, err)
	}
}
