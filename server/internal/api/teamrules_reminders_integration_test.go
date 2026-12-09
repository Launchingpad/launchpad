package api

import (
	"bytes"
	"context"
	"time"

	"github.com/google/uuid"

	"devops/internal/testdb"
)

// LAUN-293 (decisions-T86): team-rule samples of the reminder routes and of
// delete-read. They join teamRuleSamples in init.

func futureTime() string { return time.Now().Add(48 * time.Hour).UTC().Format(time.RFC3339) }

// seedReminders gives the restricted member a reminder on the hidden issue and
// one on the visible issue. A second call changes nothing.
func (f *teamFixture) seedReminders() {
	e := f.e
	for _, ref := range []string{f.hidden["issue"], f.visible} {
		testdb.MustExec(e.t, e.pool, `INSERT INTO reminders (org_id, user_id, issue_id, remind_at)
			SELECT i.org_id, $2, i.id, now() + interval '2 days' FROM issues i JOIN teams t ON t.id = i.team_id
			WHERE i.org_id = $1 AND t.key || '-' || i.number = $3
			ON CONFLICT DO NOTHING`, e.orgID, f.restrictedID, ref)
	}
}

var reminderSamples = map[string]func(f *teamFixture) teamSample{
	"PUT /issues/{issue}/reminder": func(f *teamFixture) teamSample {
		return f.issuePath("PUT", "/reminder", "", map[string]any{"remindAt": futureTime()}, f.ownRows("reminders"))
	},
	"PUT /projects/{project}/reminder": func(f *teamFixture) teamSample {
		made := uuid.NewString()
		return f.path("PUT", "/projects/"+f.hidden["project"]+"/reminder", "/projects/"+made+"/reminder", f.hidden["project"], made,
			map[string]any{"remindAt": futureTime()}, f.ownRows("reminders"))
	},
	"PUT /documents/{document}/reminder": func(f *teamFixture) teamSample {
		made := uuid.NewString()
		body := map[string]any{"remindAt": futureTime()}
		s := f.path("PUT", "/documents/"+f.hidden["document"]+"/reminder", "/documents/"+made+"/reminder", f.hidden["document"], made, body, f.ownRows("reminders"))
		s.Also = []teamSample{f.path("PUT", "/documents/"+f.plan.hiddenDocSlug+"/reminder", "/documents/made-doc-0123456789ab/reminder",
			f.plan.hiddenDocSlug, "made-doc-0123456789ab", body, f.ownRows("reminders"))}
		return s
	},
	// The list leaves out a reminder of a hidden issue (#62) and keeps the visible one.
	"GET /reminders": func(f *teamFixture) teamSample {
		f.seedReminders()
		return teamSample{Method: "GET", Path: f.orgPath("/reminders"), Check: func(b []byte) string {
			var hid, vis uuid.UUID
			ctx := context.Background()
			for ref, dst := range map[string]*uuid.UUID{f.hidden["issue"]: &hid, f.visible: &vis} {
				if err := f.e.pool.QueryRow(ctx, `SELECT i.id FROM issues i JOIN teams t ON t.id = i.team_id
					WHERE i.org_id = $1 AND t.key || '-' || i.number = $2`, f.e.orgID, ref).Scan(dst); err != nil {
					return err.Error()
				}
			}
			if bytes.Contains(b, []byte(hid.String())) {
				return "the list holds a reminder of the hidden issue: " + string(b)
			}
			if !bytes.Contains(b, []byte(vis.String())) {
				return "the list does not hold the visible reminder: " + string(b)
			}
			return ""
		}}
	},
	// Hidden read rows stay; a visible read row is deleted.
	"POST /notifications/delete-read": func(f *teamFixture) teamSample {
		testdb.MustExec(f.e.t, f.e.pool, `UPDATE notifications SET read_at = now() WHERE id = ANY($1)`,
			[]uuid.UUID{f.inbox.hiddenIssue, f.inbox.hiddenProject})
		return teamSample{Method: "POST", Path: f.orgPath("/notifications/delete-read"),
			Body: map[string]any{"before": time.Now().Add(time.Hour).UTC().Format(time.RFC3339)}, Snapshot: f.hiddenInboxRows}
	},
}

func init() {
	for k, v := range reminderSamples {
		if _, dup := teamRuleSamples[k]; dup {
			panic("reminder sample " + k + " is in teamRuleSamples twice")
		}
		teamRuleSamples[k] = v
	}
}
