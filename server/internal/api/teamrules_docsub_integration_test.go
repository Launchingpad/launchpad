package api

import "github.com/google/uuid"

// LAUN-395 (decisions-T134): the document subscribe bell, run against the
// team-rule harness (hidden, other-org and unknown documents, a limited token).
func docSubSample(method string) func(f *teamFixture) teamSample {
	return func(f *teamFixture) teamSample {
		made := uuid.NewString()
		s := f.path(method, "/documents/"+f.hidden["document"]+"/subscription", "/documents/"+made+"/subscription", f.hidden["document"], made, nil, f.ownRows("document_subscriptions"))
		s.Also = []teamSample{f.path(method, "/documents/"+f.plan.hiddenDocSlug+"/subscription", "/documents/made-doc-0123456789ab/subscription",
			f.plan.hiddenDocSlug, "made-doc-0123456789ab", nil, f.ownRows("document_subscriptions"))}
		return s
	}
}

func init() {
	for method, fn := range map[string]func(f *teamFixture) teamSample{
		"GET /documents/{document}/subscription":    docSubSample("GET"),
		"PUT /documents/{document}/subscription":    docSubSample("PUT"),
		"DELETE /documents/{document}/subscription": docSubSample("DELETE"),
	} {
		if _, dup := teamRuleSamples[method]; dup {
			panic("document subscription sample " + method + " is in teamRuleSamples twice")
		}
		teamRuleSamples[method] = fn
	}
}
