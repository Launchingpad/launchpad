package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"

	"devops/internal/tracker"
)

// LAUN-271 (decisions-T99 #12 to #14): initiatives for a restricted member.
// The fixture adds three initiatives to the Test B fixture; the samples join
// teamRuleSamples in init, as the planning ones do.

type initiativeFixture struct {
	// secret is led by HID (hidden), links the hidden project, and holds a
	// link and a document resource.
	secret uuid.UUID
	// open has no lead team (org-level) and links the shared project (ORB and
	// HID) and the hidden project; its resources hold a link, the open
	// document and the hidden project's document.
	open uuid.UUID
	// orb is led by ORB (visible to the restricted member).
	orb uuid.UUID
	// child has no lead team (org-level, visible) and sits under secret (hidden): the restricted member sees
	// it, shows no parent for it and cannot find it through ?parent=secret (LAUN-273, T145 #7).
	child uuid.UUID
}

func (f *teamFixture) addInitiativeFixture(t *testing.T) {
	t.Helper()
	e := f.e
	inf := &initiativeFixture{}
	mk := func(body map[string]any) uuid.UUID {
		var out tracker.Initiative
		e.must(http.StatusCreated, e.do("POST", f.orgPath("/initiatives"), e.chen, body)).json(t, &out)
		return out.ID
	}
	res := func(id uuid.UUID, body map[string]any) {
		e.must(http.StatusCreated, e.do("POST", f.orgPath("/initiatives/"+id.String()+"/resources"), e.chen, body))
	}
	inf.secret = mk(map[string]any{"name": "Secret initiative", "team": "HID", "projectIds": []string{f.hidden["project"]}})
	res(inf.secret, map[string]any{"label": "Secret roadmap", "url": "https://example.com/secret-roadmap"})
	inf.open = mk(map[string]any{"name": "Org roadmap", "projectIds": []string{f.hidden["project"], f.plan.shared.String()}})
	res(inf.open, map[string]any{"label": "Public link", "url": "https://example.com/public"})
	res(inf.open, map[string]any{"documentId": f.plan.openDoc.String()})
	res(inf.open, map[string]any{"label": "Hidden doc resource", "documentId": f.hidden["document"]})
	inf.orb = mk(map[string]any{"name": "Orb initiative", "team": "ORB"})
	inf.child = mk(map[string]any{"name": "Child of a hidden parent", "parentId": inf.secret.String()})
	f.hidden["initiative"] = inf.secret.String()
	var upd tracker.InitiativeUpdate
	e.must(http.StatusCreated, e.do("POST", f.orgPath("/initiatives/"+inf.secret.String()+"/updates"), e.chen,
		map[string]any{"health": "at_risk", "body": "Secret initiative status"})).json(t, &upd)
	f.hidden["initiativeUpdate"] = upd.ID.String()
	f.marks = append(f.marks, "Secret initiative status")
	f.marks = append(f.marks, "Secret initiative", "Secret roadmap", "secret-roadmap", "Hidden doc resource")
	f.inits = inf
}

func (i *initiativeFixture) secretID() uuid.UUID { return i.secret }

// bodyOf decodes a response body or reports the problem.
func decodeBody(body []byte, v any) string {
	if err := json.Unmarshal(body, v); err != nil {
		return err.Error()
	}
	return ""
}

// initiativeNumbers checks the org-level initiative the restricted member reads:
// ONE visible project (the shared one) and no issue of the hidden team in the counts (T99 #13).
func (f *teamFixture) initiativeNumbers(in tracker.Initiative) string {
	if in.ID != f.inits.open {
		return ""
	}
	if in.Rollup.ProjectCount != 1 || in.Rollup.IssueCounts.Total != 0 {
		return fmt.Sprintf("org initiative rollup = %+v, want one project and no issue", in.Rollup)
	}
	return ""
}

var initiativeSamples = map[string]func(f *teamFixture) teamSample{
	"GET /initiatives": func(f *teamFixture) teamSample {
		return teamSample{Method: "GET", Path: f.orgPath("/initiatives?limit=200&includeArchived=true"), Check: func(body []byte) string {
			var p struct {
				Items []tracker.Initiative `json:"items"`
			}
			if m := decodeBody(body, &p); m != "" {
				return m
			}
			seen := map[uuid.UUID]bool{}
			for _, in := range p.Items {
				seen[in.ID] = true
				if p := f.initiativeNumbers(in); p != "" {
					return p
				}
				// A visible child of a hidden parent shows no parent (LAUN-273, T145 #5).
				if in.ID == f.inits.child && in.ParentID != nil {
					return "the child of a hidden initiative names its parent"
				}
			}
			if seen[f.inits.secret] || !seen[f.inits.open] || !seen[f.inits.orb] || !seen[f.inits.child] {
				return fmt.Sprintf("the list holds the wrong initiatives: %v", seen)
			}
			return ""
		}}
	},
	"GET /initiatives team": func(f *teamFixture) teamSample {
		made := uuid.NewString()
		s := f.filter("/initiatives?team=", "HID", "ZZZ")
		s.Also = []teamSample{f.filter("/initiatives?team=", f.hidID.String(), made)}
		return s
	},
	// LAUN-387: ?project= with a hidden project is the empty list of a made-up id.
	"GET /initiatives project": func(f *teamFixture) teamSample {
		return f.filter("/initiatives?project=", f.hidden["project"], uuid.NewString())
	},
	// LAUN-273: ?parent= with a hidden parent is the empty list of a made-up id, even though the child is visible.
	"GET /initiatives parent": func(f *teamFixture) teamSample {
		return f.filter("/initiatives?parent=", f.hidden["initiative"], uuid.NewString())
	},
	"GET /initiatives/{initiative}": func(f *teamFixture) teamSample {
		made := uuid.NewString()
		s := f.path("GET", "/initiatives/"+f.hidden["initiative"], "/initiatives/"+made, f.hidden["initiative"], made, nil, nil)
		s.Also = []teamSample{{Kind: ruleList, Method: "GET", Path: f.orgPath("/initiatives/" + f.inits.open.String()), Check: func(body []byte) string {
			var in tracker.Initiative
			if m := decodeBody(body, &in); m != "" {
				return m
			}
			if in.Rollup.ProjectCount != 1 {
				return fmt.Sprintf("rollup projectCount = %d, want 1 (the shared project; the hidden one is not counted)", in.Rollup.ProjectCount)
			}
			return f.initiativeNumbers(in)
		}}}
		return s
	},
	"GET /initiatives/{initiative}/projects": func(f *teamFixture) teamSample {
		made := uuid.NewString()
		s := f.path("GET", "/initiatives/"+f.hidden["initiative"]+"/projects", "/initiatives/"+made+"/projects", f.hidden["initiative"], made, nil, nil)
		s.Also = []teamSample{{Kind: ruleList, Method: "GET", Path: f.orgPath("/initiatives/" + f.inits.open.String() + "/projects"), Check: listCheck(f.sharedOnly)}}
		return s
	},
	// LAUN-272: an update follows its initiative; a hidden initiative is the 404 of a missing one, no row appears.
	"GET /initiatives/{initiative}/updates": func(f *teamFixture) teamSample {
		made := uuid.NewString()
		return f.path("GET", "/initiatives/"+f.hidden["initiative"]+"/updates", "/initiatives/"+made+"/updates", f.hidden["initiative"], made, nil, nil)
	},
	"POST /initiatives/{initiative}/updates": func(f *teamFixture) teamSample {
		made := uuid.NewString()
		return f.path("POST", "/initiatives/"+f.hidden["initiative"]+"/updates", "/initiatives/"+made+"/updates", f.hidden["initiative"], made,
			map[string]any{"health": "on_track", "body": "probe"}, f.rows("initiative_updates"))
	},
	"GET /initiatives/{initiative}/updates/{update}": func(f *teamFixture) teamSample {
		made, madeU := uuid.NewString(), uuid.NewString()
		return f.path("GET", "/initiatives/"+f.hidden["initiative"]+"/updates/"+f.hidden["initiativeUpdate"], "/initiatives/"+made+"/updates/"+madeU,
			f.hidden["initiative"], made, nil, nil)
	},
	"PATCH /initiatives/{initiative}/updates/{update}": func(f *teamFixture) teamSample {
		made, madeU := uuid.NewString(), uuid.NewString()
		return f.path("PATCH", "/initiatives/"+f.hidden["initiative"]+"/updates/"+f.hidden["initiativeUpdate"], "/initiatives/"+made+"/updates/"+madeU,
			f.hidden["initiative"], made, map[string]any{"body": "probe"}, f.rows("initiative_updates"))
	},
	"DELETE /initiatives/{initiative}/updates/{update}": func(f *teamFixture) teamSample {
		made, madeU := uuid.NewString(), uuid.NewString()
		return f.path("DELETE", "/initiatives/"+f.hidden["initiative"]+"/updates/"+f.hidden["initiativeUpdate"], "/initiatives/"+made+"/updates/"+madeU,
			f.hidden["initiative"], made, nil, f.rows("initiative_updates"))
	},
	"GET /initiatives/{initiative}/resources": func(f *teamFixture) teamSample {
		made := uuid.NewString()
		s := f.path("GET", "/initiatives/"+f.hidden["initiative"]+"/resources", "/initiatives/"+made+"/resources", f.hidden["initiative"], made, nil, nil)
		s.Also = []teamSample{{Kind: ruleList, Method: "GET", Path: f.orgPath("/initiatives/" + f.inits.open.String() + "/resources"),
			Check: listCheck(func(rs []tracker.InitiativeResource) string {
				var labels []string
				for _, r := range rs {
					labels = append(labels, r.Label)
				}
				if got := strings.Join(labels, ","); got != "Public link,Open doc" {
					return fmt.Sprintf("resources = %q, want the link and the open document only", got)
				}
				return ""
			})}}
		return s
	},
}

// sharedOnly: the org-level initiative links the shared and the hidden project; the restricted
// member lists the shared one, with team ORB only.
func (f *teamFixture) sharedOnly(ps []tracker.Project) string {
	if len(ps) != 1 || ps[0].ID != f.plan.shared {
		return fmt.Sprintf("projects = %d items, want the shared project only", len(ps))
	}
	return f.sharedSeen(ps)
}

func init() {
	for k, v := range initiativeSamples {
		if _, dup := teamRuleSamples[k]; dup {
			panic("initiative sample " + k + " is in teamRuleSamples twice")
		}
		teamRuleSamples[k] = v
	}
}
