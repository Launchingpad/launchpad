package notify

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"sort"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"devops/internal/dbq"
	"devops/internal/login"
	"devops/internal/notify/mail"
)

// The digest mail of the sender (LAUN-295, docs/internal/decisions-T97-email-digest-quiet-hours.md
// #13 to #20). The rows of one recipient, across issues and projects, go out
// as ONE mail under one batch id. Every row is checked again at send time.

// digestItem is a kept row and what the mail shows of it.
type digestItem struct {
	dec  rowDecision
	item mail.DigestItem
}

type issueCheck struct {
	issue dbq.GetMailIssueRow
	state string // "" ok; else the skip reason
}

type projectCheck struct {
	name, orgSlug string
	state         string
}

// sendDigest decides, builds and sends one digest, then records the result for
// every row of the group. A row that cannot be mailed is skipped with its
// reason; a digest with nothing left is never sent (#15).
func (s *Sender) sendDigest(ctx context.Context, g *group, res *SendResult, to string, skip func([]uuid.UUID, string) error) error {
	rctx, cancel := recordCtx(ctx)
	defer cancel()
	now := s.now()

	states, err := s.q.ListMailRowStates(ctx, dbq.ListMailRowStatesParams{OrgID: g.org, Ids: g.ids()})
	if err != nil {
		return fmt.Errorf("row states: %w", err)
	}
	stateBy := make(map[uuid.UUID]dbq.ListMailRowStatesRow, len(states))
	for _, st := range states {
		stateBy[st.ID] = st
	}
	prefs, settings, err := s.loadPrefs(ctx, g)
	if err != nil {
		return err
	}

	issues := map[uuid.UUID]*issueCheck{}
	projects := map[uuid.UUID]*projectCheck{}
	skips := map[string][]uuid.UUID{}
	var kept []digestItem
	for _, r := range g.rows {
		// A row the person already read or archived in the inbox is not mailed.
		// An email-only row is never "read".
		if st, ok := stateBy[r.ID]; ok && st.Inbox && (st.ReadAt != nil || st.ArchivedAt != nil) {
			skips["read"] = append(skips["read"], r.ID)
			continue
		}
		// A row the person snoozed is not mailed: it comes back to the top of the
		// inbox when the snooze ends, and the mail would be stale by then (LAUN-402).
		if st, ok := stateBy[r.ID]; ok && st.Inbox && st.SnoozedUntil != nil && st.SnoozedUntil.After(now) {
			skips["snoozed"] = append(skips["snoozed"], r.ID)
			continue
		}
		var di digestItem
		if r.Kind == string(EventProjectFollow) && r.ProjectID != nil {
			pc, ok := projects[*r.ProjectID]
			if !ok {
				if pc, err = s.checkProject(ctx, g, *r.ProjectID); err != nil {
					return err
				}
				projects[*r.ProjectID] = pc
			}
			if pc.state != "" {
				skips[pc.state] = append(skips[pc.state], r.ID)
				continue
			}
			item := mail.DigestItem{Kind: r.Kind, Project: pc.name,
				URL: s.baseURL + "/" + url.PathEscape(pc.orgSlug) + "/projects/" + r.ProjectID.String()}
			// A follow of an issue event names the issue: it must exist and its
			// team must still be visible, and only its identifier is listed (T73).
			if r.IssueID != nil {
				ic, ok := issues[*r.IssueID]
				if !ok {
					if ic, err = s.checkIssue(ctx, g, *r.IssueID); err != nil {
						return err
					}
					issues[*r.IssueID] = ic
				}
				if ic.state != "" {
					skips[ic.state] = append(skips[ic.state], r.ID)
					continue
				}
				item.Identifier = fmt.Sprintf("%s-%d", ic.issue.TeamKey, ic.issue.Number)
				item.URL = s.baseURL + "/" + url.PathEscape(ic.issue.OrgSlug) + "/issue/" + url.PathEscape(item.Identifier)
			}
			var d struct {
				What      string `json:"what"`
				StateType string `json:"stateType"`
			}
			_ = json.Unmarshal(r.Data, &d) // a bad row falls back to the generic sentence
			item.What, item.StateType = d.What, d.StateType
			got := Resolve(prefs, nil, Event(r.Kind), settings)
			if !got.Email.On {
				skips["disabled"] = append(skips["disabled"], r.ID)
				continue
			}
			di = digestItem{dec: rowDecision{row: r, source: got.Email.Source}, item: item}
		} else if r.Kind == string(EventProjectUpdateDue) && r.ProjectID != nil {
			pc, ok := projects[*r.ProjectID]
			if !ok {
				if pc, err = s.checkProject(ctx, g, *r.ProjectID); err != nil {
					return err
				}
				projects[*r.ProjectID] = pc
			}
			if pc.state != "" {
				skips[pc.state] = append(skips[pc.state], r.ID)
				continue
			}
			got := Resolve(prefs, nil, Event(r.Kind), settings)
			if !got.Email.On {
				skips["disabled"] = append(skips["disabled"], r.ID)
				continue
			}
			di = digestItem{dec: rowDecision{row: r, source: got.Email.Source},
				item: mail.DigestItem{Kind: r.Kind, Project: pc.name,
					URL: s.baseURL + "/" + url.PathEscape(pc.orgSlug) + "/projects/" + r.ProjectID.String()}}
		} else if r.Kind != string(EventProjectUpdateDue) && r.Kind != string(EventProjectFollow) && r.IssueID != nil {
			ic, ok := issues[*r.IssueID]
			if !ok {
				if ic, err = s.checkIssue(ctx, g, *r.IssueID); err != nil {
					return err
				}
				issues[*r.IssueID] = ic
			}
			if ic.state != "" {
				skips[ic.state] = append(skips[ic.state], r.ID)
				continue
			}
			team := ic.issue.TeamID
			got := Resolve(prefs, &team, Event(r.Kind), settings)
			if !got.Email.On {
				skips["disabled"] = append(skips["disabled"], r.ID)
				continue
			}
			ident := fmt.Sprintf("%s-%d", ic.issue.TeamKey, ic.issue.Number)
			di = digestItem{dec: rowDecision{row: r, source: got.Email.Source, team: team},
				item: mail.DigestItem{Kind: r.Kind, Identifier: ident, Title: ic.issue.Title, TeamKey: ic.issue.TeamKey,
					URL: s.baseURL + "/" + url.PathEscape(ic.issue.OrgSlug) + "/issue/" + url.PathEscape(ident)}}
		} else {
			skips["disabled"] = append(skips["disabled"], r.ID)
			continue
		}
		kept = append(kept, di)
	}
	for _, reason := range []string{"read", "snoozed", "disabled", SkipAccessRemoved} {
		if err := skip(skips[reason], reason); err != nil {
			return err
		}
	}
	if len(kept) == 0 {
		return nil // never send an empty digest
	}
	keep := make([]rowDecision, len(kept))
	keepIDs := make([]uuid.UUID, len(kept))
	for i, k := range kept {
		keep[i], keepIDs[i] = k.dec, k.dec.row.ID
	}

	// A digest is ONE mail for the rate cap (T13 #23).
	since := now.Add(-RateWindow)
	sent, err := s.q.CountRecentMailBatches(ctx, dbq.CountRecentMailBatchesParams{OrgID: g.org, RecipientID: g.recipient, Since: &since})
	if err != nil {
		return fmt.Errorf("rate count: %w", err)
	}
	if sent >= RateCap {
		return skip(keepIDs, "rate_cap")
	}
	notEmailed, err := s.q.CountUnreportedRateCapped(ctx, dbq.CountUnreportedRateCappedParams{OrgID: g.org, RecipientID: g.recipient})
	if err != nil {
		return fmt.Errorf("rate capped count: %w", err)
	}

	if err := s.digestNames(ctx, g.org, kept); err != nil {
		return fmt.Errorf("build: %w", err)
	}
	items, more := collapseDigest(kept)

	targets := digestTargets(keep)
	token, err := s.newToken(ctx, g, targets, now)
	if err != nil {
		return fmt.Errorf("build: %w", err)
	}
	slug := s.orgSlug(issues, projects)
	out, err := mail.BuildDigest(mail.DigestInput{
		Items: items, More: more, NotEmailed: int(notEmailed),
		SettingsURL:    s.baseURL + "/" + url.PathEscape(slug) + "/settings/notifications",
		UnsubscribeURL: s.baseURL + "/unsubscribe/" + token,
	})
	if err != nil {
		return fmt.Errorf("build: %w", err)
	}
	msg := login.Message{To: to, Subject: out.Subject, Text: out.Text, HTML: out.HTML, Headers: s.mailHeaders(token, g.batch)}
	before := res.Mails
	if err := s.transmit(ctx, rctx, g, keep, msg, now, res); err != nil {
		return err
	}
	if res.Mails > before {
		res.Digests++
	}
	return nil
}

// orgSlug is the slug of the digest's org, read from any row's issue or project.
func (s *Sender) orgSlug(issues map[uuid.UUID]*issueCheck, projects map[uuid.UUID]*projectCheck) string {
	for _, ic := range issues {
		if ic.state == "" {
			return ic.issue.OrgSlug
		}
	}
	for _, pc := range projects {
		if pc.state == "" {
			return pc.orgSlug
		}
	}
	return ""
}

func (s *Sender) checkIssue(ctx context.Context, g *group, id uuid.UUID) (*issueCheck, error) {
	issue, err := s.q.GetMailIssue(ctx, dbq.GetMailIssueParams{OrgID: g.org, ID: id})
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && (issue.IssueArchivedAt != nil || issue.TeamArchivedAt != nil)) {
		return &issueCheck{state: "disabled"}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("issue: %w", err)
	}
	// T20 #63: the recipient must still see the issue's team at send time.
	sees, err := s.q.MailRecipientSeesTeam(ctx, dbq.MailRecipientSeesTeamParams{OrgID: g.org, UserID: g.recipient, TeamID: issue.TeamID})
	if err != nil {
		return nil, fmt.Errorf("access: %w", err)
	}
	if !sees {
		return &issueCheck{state: SkipAccessRemoved}, nil
	}
	return &issueCheck{issue: issue}, nil
}

func (s *Sender) checkProject(ctx context.Context, g *group, id uuid.UUID) (*projectCheck, error) {
	proj, err := s.q.GetMailProject(ctx, dbq.GetMailProjectParams{OrgID: g.org, ID: id})
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && proj.ProjectArchivedAt != nil) {
		return &projectCheck{state: "disabled"}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("project: %w", err)
	}
	sees, err := s.q.MailRecipientSeesProject(ctx, dbq.MailRecipientSeesProjectParams{OrgID: g.org, UserID: g.recipient, ProjectID: id})
	if err != nil {
		return nil, fmt.Errorf("access: %w", err)
	}
	if !sees {
		return &projectCheck{state: SkipAccessRemoved}, nil
	}
	return &projectCheck{name: proj.Name, orgSlug: proj.OrgSlug}, nil
}

// digestNames fills the actor and state names of the items from the ids in the
// rows (a name is read now, so a rename never leaves stale text).
func (s *Sender) digestNames(ctx context.Context, org uuid.UUID, kept []digestItem) error {
	var actorIDs, stateIDs []uuid.UUID
	datas := make([]rowData, len(kept))
	for i, k := range kept {
		if err := json.Unmarshal(k.dec.row.Data, &datas[i]); err != nil {
			return errors.New("row data is not readable")
		}
		if k.dec.row.ActorID != nil {
			actorIDs = append(actorIDs, *k.dec.row.ActorID)
		}
		for _, id := range []*uuid.UUID{datas[i].From, datas[i].To} {
			if id != nil {
				stateIDs = append(stateIDs, *id)
			}
		}
	}
	actors := map[uuid.UUID]string{}
	if len(actorIDs) > 0 {
		us, err := s.q.ListUserNamesByIDs(ctx, actorIDs)
		if err != nil {
			return err
		}
		for _, u := range us {
			actors[u.ID] = u.Name
		}
	}
	states := map[uuid.UUID]string{}
	if len(stateIDs) > 0 {
		ss, err := s.q.ListStateNamesByIDs(ctx, dbq.ListStateNamesByIDsParams{OrgID: org, Ids: stateIDs})
		if err != nil {
			return err
		}
		for _, st := range ss {
			states[st.ID] = st.Name
		}
	}
	for i := range kept {
		it := &kept[i].item
		if a := kept[i].dec.row.ActorID; a != nil {
			it.Actor = actors[*a]
		}
		if datas[i].From != nil {
			it.FromState = states[*datas[i].From]
		}
		if datas[i].To != nil {
			it.ToState = states[*datas[i].To]
		}
	}
	return nil
}

// digestTargets are the distinct {event, teamId} of the kept rows: the
// unsubscribe token's targets (T97 #20). The level is `team` when the value
// came from a team row, else `global` (T13 #25).
func digestTargets(keep []rowDecision) []target {
	seen := map[string]bool{}
	var out []target
	for _, e := range Events {
		for _, k := range keep {
			if Event(k.row.Kind) != e {
				continue
			}
			t := target{Event: string(e)}
			if k.source == SourceTeam {
				team := k.team
				t.TeamID = &team
			}
			key := t.Event + "|"
			if t.TeamID != nil {
				key += t.TeamID.String()
			}
			if !seen[key] {
				seen[key] = true
				out = append(out, t)
			}
		}
	}
	return out
}

// mailHeaders are the headers of one mail: the batch id as Message-ID and the
// one-click unsubscribe pair (T13 #25).
func (s *Sender) mailHeaders(token string, batch uuid.UUID) map[string]string {
	host := "launchpad.invalid"
	if u, err := url.Parse(s.baseURL); err == nil && u.Hostname() != "" {
		host = u.Hostname()
	}
	return map[string]string{
		"Message-ID":            "<" + batch.String() + "@" + host + ">",
		"List-Unsubscribe":      "<" + s.baseURL + "/api/v1/notifications/unsubscribe/" + token + ">",
		"List-Unsubscribe-Post": "List-Unsubscribe=One-Click",
	}
}

// collapseDigest folds the changes of one kind on one issue (or one project)
// into one item with a count (T97 #10), then caps the list by section
// priority. Oldest first within a group, so a collapsed state change reads
// from the first state to the last. more counts the changes left out of the cap.
func collapseDigest(kept []digestItem) ([]mail.DigestItem, int) {
	sort.SliceStable(kept, func(i, j int) bool {
		return kept[i].dec.row.CreatedAt.Before(kept[j].dec.row.CreatedAt)
	})
	type key struct {
		kind    string
		issue   uuid.UUID
		project uuid.UUID
		what    string // a project_follow item folds only with the same what
	}
	idx := map[key]int{}
	var out []mail.DigestItem
	for _, k := range kept {
		r := k.dec.row
		ky := key{kind: r.Kind, what: k.item.What + "|" + k.item.StateType}
		if r.Kind == string(EventProjectUpdateDue) {
			ky.project = derefID(r.ProjectID)
		} else if r.Kind == string(EventProjectFollow) {
			ky.project, ky.issue = derefID(r.ProjectID), derefID(r.IssueID)
		} else {
			ky.issue = derefID(r.IssueID)
		}
		i, ok := idx[ky]
		if !ok {
			idx[ky] = len(out)
			it := k.item
			it.Count = 1
			out = append(out, it)
			continue
		}
		it := &out[i]
		it.Count++
		it.Actor = k.item.Actor // the latest
		if k.item.ToState != "" {
			it.ToState = k.item.ToState
		}
	}
	return mail.CapDigest(out)
}
