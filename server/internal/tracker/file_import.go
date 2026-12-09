package tracker

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"devops/internal/auth"
	"devops/internal/database"
	"devops/internal/dbq"
	"devops/internal/fileimport"
	"devops/internal/httpx"
)

// The file import (LAUN-320, docs/internal/decisions-T102-file-import.md): the
// rows of a CSV or Jira export become issues of ONE team, in ONE transaction,
// with no event and no notification (T4 #14). Numbers come from the team
// counter. The memory is import_mappings (source = the admin's source name).

// File import modes.
const (
	FileImportDryRun = "dry_run"
	FileImportRun    = "import"
	FileImportVerify = "verify"
)

const (
	maxImportValues   = 50     // distinct values and row errors listed in an answer
	maxImportLabels   = 100    // labels one import may create
	maxExternalIDLen  = 200    // runes of an external id
	maxImportComments = 10000  // comments one import may make
	maxCommentRunes   = 100000 // the comments table CHECK
	importLockWait    = "10s"  // how long the import waits for a lock (the org import lock, the parent lock, a row)
	importLabelColor  = "#95a2b3"
)

var sourceRe = regexp.MustCompile(`^[a-z0-9_-]{1,32}$`)

// FileImportInput is one request. Rows come from internal/fileimport.
type FileImportInput struct {
	Team         string
	Source       string
	Mode         string
	Rows         []fileimport.Row
	StateMap     map[string]string // file value -> state name of the team
	UserMap      map[string]string // file value -> username of an org member
	CreateLabels bool
	// UpdateExisting (LAUN-384, opt-in, never the default): a row whose external
	// id maps to a live issue of the SAME team updates it, instead of being skipped.
	UpdateExisting bool
	// DateFormat (LAUN-385): how a numeric date is read, auto (default), dmy or mdy.
	DateFormat string
	// ParseErrors are the rows the parser already dropped (counted in the answer).
	ParseErrors []fileimport.RowError
}

// ImportUnmatched counts a kind of value that matched nothing, with the
// distinct values (at most 50). The values go to the admin, who needs them to
// fix a map; they are never stored or logged.
type ImportUnmatched struct {
	Count  int      `json:"count"`
	Values []string `json:"values"`
}

// ImportStateUse is how one file status value was resolved.
type ImportStateUse struct {
	Value string `json:"value"`
	State string `json:"state"`
	How   string `json:"how"` // map, name, type or default
	Rows  int    `json:"rows"`
}

// ImportVerify is the verify result.
type ImportVerify struct {
	Expected int   `json:"expected"`
	Found    int   `json:"found"`
	Missing  int   `json:"missing"`
	Lines    []int `json:"missingLines"`
	OK       bool  `json:"ok"`
}

// FileImportResult holds counts and fixed reasons only; never file content.
type FileImportResult struct {
	Mode       string `json:"mode"`
	DryRun     bool   `json:"dryRun"`
	Committed  bool   `json:"committed"`
	Idempotent bool   `json:"idempotent"` // the file had an external id column
	Team       string `json:"team"`

	Rows          int `json:"rows"`
	Created       int `json:"created"`
	Skipped       int `json:"skipped"`       // already imported (same external id), not updated
	Updated       int `json:"updated"`       // updateExisting: an existing issue the file changed
	Unchanged     int `json:"unchanged"`     // updateExisting: an existing issue the file left as it was
	UpdateRefused int `json:"updateRefused"` // updateExisting: an existing issue of another team, or archived: never touched
	Errors        int `json:"errors"`
	Assigned      int `json:"assigned"`
	Labelled      int `json:"labelled"`
	ParentsOK     int `json:"parentsSet"`

	UnmatchedAssignees ImportUnmatched `json:"unmatchedAssignees"`
	UnmatchedStates    ImportUnmatched `json:"unmatchedStates"`
	MissingLabels      ImportUnmatched `json:"missingLabels"`
	LabelsCreated      int             `json:"labelsCreated"`
	AltIDsSkipped      int             `json:"altIdsSkipped"` // an alternate id that another row or mapping already holds
	ParentsUnresolved  int             `json:"parentsUnresolved"`
	ParentsDropped     int             `json:"parentsDropped"` // self parent or a cycle in the file
	PriorityUnknown    int             `json:"priorityUnknown"`
	DueInvalid         int             `json:"dueDateInvalid"`
	EstimateInvalid    int             `json:"estimateInvalid"`
	TitlesCut          int             `json:"titlesCut"`
	DescriptionsCut    int             `json:"descriptionsCut"`
	// LAUN-385. Dates and comments are written on CREATE only.
	DatesSet                int              `json:"datesSet"`     // issues given the file's created time
	DatesInvalid            int              `json:"datesInvalid"` // a created or updated time that did not read, or lies in the future
	CommentsCreated         int              `json:"commentsCreated"`
	CommentsCut             int              `json:"commentsCut"`             // a body cut to the comment limit
	CommentsDropped         int              `json:"commentsDropped"`         // over the per-row or per-file cap
	UnmatchedCommentAuthors ImportUnmatched  `json:"unmatchedCommentAuthors"` // kept as text in the comment; no login made
	States                  []ImportStateUse `json:"states"`

	RowErrors []fileimport.RowError `json:"rowErrors"`
	Verify    *ImportVerify         `json:"verify,omitempty"`
}

var errFileImportRollback = errors.New("file import dry run")

type importPlan struct {
	row      *fileimport.Row
	state    dbq.WorkflowState
	priority int16
	assignee *uuid.UUID
	labelIDs []uuid.UUID
	due      *time.Time
	estimate *int32
	title    string
	desc     string
	id       uuid.UUID
	existing bool // update path: the issue id is in id
	// What the file said AND the importer understood. The update path changes a
	// field only when its flag is true: an unmatched state, an unknown priority
	// word, a bad date or an unmatched person never changes or clears a live value.
	stateOK, priorityOK bool
	created, updated    *time.Time // LAUN-385: from the file, create only
	comments            []planComment
}

type planComment struct {
	author  *uuid.UUID
	body    string
	created time.Time
}

// importTimes reads the created and updated times of a row. A value that does
// not read, lies after now or before 1970 is not used and is counted. With one
// time, the other is the same; updated never precedes created.
func importTimes(r *fileimport.Row, order string, now time.Time) (created, updated *time.Time, invalid int) {
	get := func(s string) *time.Time {
		if strings.TrimSpace(s) == "" {
			return nil
		}
		t, ok := fileimport.Timestamp(s, order)
		if !ok || t.After(now) {
			invalid++
			return nil
		}
		return &t
	}
	created, updated = get(r.Created), get(r.Updated)
	switch {
	case created == nil && updated != nil:
		c := *updated
		created = &c
	case created != nil && updated == nil:
		u := *created
		updated = &u
	case created != nil && updated != nil && updated.Before(*created):
		u := *created
		updated = &u
	}
	return
}

type unmatchedSet struct {
	res  *ImportUnmatched
	seen map[string]bool
}

func (u *unmatchedSet) add(v string) {
	u.res.Count++
	k := strings.ToLower(v)
	if !u.seen[k] && len(u.res.Values) < maxImportValues {
		u.seen[k] = true
		u.res.Values = append(u.res.Values, v)
	}
}

func cutRunes(s string, n int) (string, bool) {
	if utf8.RuneCountInString(s) <= n {
		return s, false
	}
	return string([]rune(s)[:n]), true
}

// ImportFileIssues runs a file import. org.Access is the caller's team set
// (an admin sees every team). It writes no event.
func (s *Service) ImportFileIssues(ctx context.Context, org *auth.Org, p *auth.Principal, in FileImportInput) (FileImportResult, error) {
	res := FileImportResult{Mode: in.Mode, DryRun: in.Mode == FileImportDryRun,
		UnmatchedAssignees: ImportUnmatched{Values: []string{}}, UnmatchedStates: ImportUnmatched{Values: []string{}}, UnmatchedCommentAuthors: ImportUnmatched{Values: []string{}},
		MissingLabels: ImportUnmatched{Values: []string{}}, States: []ImportStateUse{}, RowErrors: []fileimport.RowError{}}
	switch in.Mode {
	case FileImportDryRun, FileImportRun, FileImportVerify:
	default:
		return res, httpx.Invalid("mode must be dry_run, import or verify")
	}
	if !sourceRe.MatchString(in.Source) || in.Source == "linear" {
		return res, httpx.Invalid("source must be 1-32 characters of a-z, 0-9, - or _, and not linear")
	}
	if !fileimport.ValidDateOrder(in.DateFormat) {
		return res, httpx.Invalid("dateFormat must be auto, dmy or mdy")
	}
	if strings.TrimSpace(in.Team) == "" {
		return res, httpx.Invalid("team is required")
	}
	if len(in.Rows) == 0 && len(in.ParseErrors) == 0 {
		return res, httpx.Invalid("the file has no rows")
	}
	// A copy with every text field cleaned: a NUL byte in a value must never
	// reach the database (it would be a 500). The parsers clean too; this is
	// the guard for any caller.
	rows := make([]fileimport.Row, len(in.Rows))
	for i := range in.Rows {
		rows[i] = in.Rows[i]
		rows[i].Sanitize()
	}
	in.Rows = rows
	res.Rows = len(in.Rows) + len(in.ParseErrors)
	addErr := func(line int, reason string) {
		res.Errors++
		if len(res.RowErrors) < maxImportValues {
			res.RowErrors = append(res.RowErrors, fileimport.RowError{Line: line, Reason: reason})
		}
	}
	for _, e := range in.ParseErrors {
		addErr(e.Line, e.Reason)
	}

	err := database.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		// A lock held by another import or a long change must not hold this
		// request for ever (the server's write timeout is 60 s).
		if _, err := tx.Exec(ctx, "SET LOCAL lock_timeout = '"+importLockWait+"'"); err != nil {
			return fmt.Errorf("lock timeout: %w", err)
		}
		if in.Mode != FileImportVerify {
			if err := q.ImportLockOrg(ctx, org.ID); err != nil {
				return fmt.Errorf("import lock: %w", err)
			}
		}
		team, err := resolveTeam(ctx, q, org, in.Team)
		if err != nil {
			return invalidRef(err, "unknown team %q", cutShort(in.Team))
		}
		res.Team = team.Key

		// Mappings: which external ids this source already made.
		var ids []string
		for i := range in.Rows {
			if in.Rows[i].ExternalID != "" {
				ids = append(ids, in.Rows[i].ExternalID)
			}
			ids = append(ids, in.Rows[i].AltIDs...)
			if in.Rows[i].Parent != "" {
				ids = append(ids, in.Rows[i].Parent)
			}
		}
		type mapped struct {
			id     uuid.UUID
			exists bool
		}
		known := map[string]mapped{}
		if len(ids) > 0 {
			ms, err := q.FileImportListMappings(ctx, dbq.FileImportListMappingsParams{OrgID: org.ID, Source: in.Source, SourceIds: ids})
			if err != nil {
				return fmt.Errorf("list mappings: %w", err)
			}
			for _, m := range ms {
				known[m.SourceID] = mapped{m.TargetID, m.IssueExists}
			}
		}
		for i := range in.Rows {
			if in.Rows[i].ExternalID != "" {
				res.Idempotent = true
			}
		}

		if in.Mode == FileImportVerify {
			v := &ImportVerify{Lines: []int{}}
			for i := range in.Rows {
				r := &in.Rows[i]
				if r.ExternalID == "" || strings.TrimSpace(r.Title) == "" {
					continue // the import skips a row with no title: nothing to find
				}
				v.Expected++
				if m, ok := known[r.ExternalID]; ok && m.exists {
					v.Found++
				} else {
					v.Missing++
					if len(v.Lines) < maxImportValues {
						v.Lines = append(v.Lines, r.Line)
					}
				}
			}
			v.OK = v.Missing == 0
			res.Verify = v
			return errFileImportRollback // read only
		}

		// States of the team.
		all, err := q.ImportListTeamStates(ctx, dbq.ImportListTeamStatesParams{OrgID: org.ID, TeamID: team.ID})
		if err != nil {
			return fmt.Errorf("list states: %w", err)
		}
		var states []dbq.WorkflowState
		for _, st := range all {
			if st.ArchivedAt == nil {
				states = append(states, st)
			}
		}
		sort.SliceStable(states, func(i, j int) bool { return states[i].Position < states[j].Position })
		byName := map[string]dbq.WorkflowState{}
		byType := map[string]dbq.WorkflowState{}
		for _, st := range states {
			byName[strings.ToLower(st.Name)] = st
			if _, ok := byType[st.Type]; !ok {
				byType[st.Type] = st
			}
		}
		def, ok := dbq.WorkflowState{}, false
		if team.DefaultStateID != nil {
			for _, st := range states {
				if st.ID == *team.DefaultStateID {
					def, ok = st, true
				}
			}
		}
		if !ok {
			if def, ok = byType["backlog"]; !ok {
				return httpx.Invalid("team %s has no default state", team.Key)
			}
		}
		stateMap := map[string]dbq.WorkflowState{}
		for k, v := range in.StateMap {
			st, ok := byName[strings.ToLower(strings.TrimSpace(v))]
			if !ok {
				return httpx.Invalid("stateMap names a state that team %s does not have", team.Key)
			}
			stateMap[strings.ToLower(strings.TrimSpace(k))] = st
		}

		// Members, by username and by address (kept in memory only).
		members, err := q.FileImportListMembers(ctx, org.ID)
		if err != nil {
			return fmt.Errorf("list members: %w", err)
		}
		byUser := map[string]uuid.UUID{}
		byMail := map[string]uuid.UUID{}
		for _, m := range members {
			byUser[strings.ToLower(m.Username)] = m.ID
			if m.Email != nil && *m.Email != "" {
				byMail[strings.ToLower(*m.Email)] = m.ID
			}
		}
		userMap := map[string]uuid.UUID{}
		for k, v := range in.UserMap {
			id, ok := byUser[strings.ToLower(strings.TrimSpace(v))]
			if !ok {
				return httpx.Invalid("userMap names a user who is not a member of this org")
			}
			userMap[strings.ToLower(strings.TrimSpace(k))] = id
		}

		// Labels, by name: the team's label wins over an org label (T21).
		wanted := map[string]string{}
		for i := range in.Rows {
			for _, l := range in.Rows[i].Labels {
				if l = strings.TrimSpace(l); l != "" && utf8.RuneCountInString(l) <= 100 {
					wanted[strings.ToLower(l)] = l
				}
			}
			// A Jira issue type becomes a label only when it already exists
			// or the admin asked for labels to be made.
			if t := in.Rows[i].IssueType; t != "" && utf8.RuneCountInString(t) <= 100 {
				wanted[strings.ToLower(t)] = t
			}
		}
		labelIDs := map[string]uuid.UUID{}
		findLabels := func(names []string) error {
			if len(names) == 0 {
				return nil
			}
			found, err := q.FindLabels(ctx, dbq.FindLabelsParams{OrgID: org.ID, TeamID: &team.ID, Ids: []uuid.UUID{}, Names: names})
			if err != nil {
				return fmt.Errorf("find labels: %w", err)
			}
			for _, l := range found {
				k := strings.ToLower(l.Name)
				if _, seen := labelIDs[k]; !seen || l.TeamID != nil {
					labelIDs[k] = l.ID
				}
			}
			return nil
		}
		keys := make([]string, 0, len(wanted))
		for k := range wanted {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		if err := findLabels(keys); err != nil {
			return err
		}
		var missing []string
		for _, k := range keys {
			if _, ok := labelIDs[k]; !ok {
				missing = append(missing, k)
			}
		}
		if in.CreateLabels && len(missing) > 0 {
			n := 0
			for _, k := range missing {
				if n >= maxImportLabels {
					break
				}
				if err := q.InsertLabelIfAbsent(ctx, dbq.InsertLabelIfAbsentParams{OrgID: org.ID, Name: wanted[k], Color: importLabelColor}); err != nil {
					return fmt.Errorf("insert label: %w", err)
				}
				n++
			}
			if err := findLabels(missing); err != nil {
				return err
			}
			for _, k := range missing {
				if _, ok := labelIDs[k]; ok {
					res.LabelsCreated++
				}
			}
		}

		// Pass 1: classify every row.
		unAssignee := unmatchedSet{&res.UnmatchedAssignees, map[string]bool{}}
		unState := unmatchedSet{&res.UnmatchedStates, map[string]bool{}}
		unLabel := unmatchedSet{&res.MissingLabels, map[string]bool{}}
		unCommenter := unmatchedSet{&res.UnmatchedCommentAuthors, map[string]bool{}}
		clock := s.now()
		commentTotal := 0
		stateUse := map[string]*ImportStateUse{}
		seenExt := map[string]bool{}
		extSet := map[string]bool{} // every external id of the file: an alternate id may not take one
		for i := range in.Rows {
			if in.Rows[i].ExternalID != "" {
				extSet[in.Rows[i].ExternalID] = true
			}
		}
		byExt := map[string]uuid.UUID{} // external or alternate id -> issue id (existing or new)
		// An alternate id (Jira's numeric issue id) is only an alias for the
		// parent column. It is skipped, and counted, when another row's
		// external id, another row's alias or a mapping of an earlier run
		// already holds it: it must never silently re-point a parent.
		claimAlt := func(k string, id uuid.UUID) bool {
			if k == "" || utf8.RuneCountInString(k) > maxExternalIDLen {
				res.AltIDsSkipped++
				return false
			}
			if extSet[k] {
				res.AltIDsSkipped++
				return false
			}
			if prev, ok := byExt[k]; ok && prev != id {
				res.AltIDsSkipped++
				return false
			}
			if m, ok := known[k]; ok && m.exists && m.id != id {
				res.AltIDsSkipped++
				return false
			}
			byExt[k] = id
			return true
		}
		var plans, updPlans []*importPlan
		for i := range in.Rows {
			r := &in.Rows[i]
			var existingID uuid.UUID
			isExisting := false
			title, cut := cutRunes(strings.TrimSpace(r.Title), 500)
			if title == "" {
				addErr(r.Line, "the title is empty")
				continue
			}
			if utf8.RuneCountInString(r.ExternalID) > maxExternalIDLen {
				addErr(r.Line, "the external id is too long")
				continue
			}
			if r.ExternalID != "" {
				if seenExt[r.ExternalID] {
					addErr(r.Line, "the external id is repeated in the file")
					continue
				}
				seenExt[r.ExternalID] = true
				if m, ok := known[r.ExternalID]; ok && m.exists {
					byExt[r.ExternalID] = m.id
					for _, a := range r.AltIDs {
						claimAlt(a, m.id)
					}
					if !in.UpdateExisting {
						res.Skipped++
						continue
					}
					existingID = m.id
					isExisting = true
				}
			}
			if cut {
				res.TitlesCut++
			}
			pl := &importPlan{row: r, title: title, existing: isExisting, id: existingID}
			// The source key stays visible in the text (decisions-T102 #20): one
			// line, on create only. The description is cut to leave room for it.
			tail := ""
			if r.ExternalID != "" {
				tail = "Imported from " + in.Source + " " + r.ExternalID
			}
			limit := maxDescriptionRunes
			if tail != "" {
				limit -= utf8.RuneCountInString(tail) + 2
			}
			desc, dcut := cutRunes(r.Description, limit)
			if dcut {
				res.DescriptionsCut++
			}
			if tail != "" {
				if strings.TrimSpace(desc) == "" {
					desc = tail
				} else {
					desc = strings.TrimRight(desc, "\n ") + "\n\n" + tail
				}
			}
			pl.desc = desc

			// State: stateMap, name, type table, else the team default.
			value := strings.TrimSpace(r.State)
			st, how := def, "default"
			if value != "" {
				lv := strings.ToLower(value)
				if m, ok := stateMap[lv]; ok {
					st, how = m, "map"
				} else if m, ok := byName[lv]; ok {
					st, how = m, "name"
				} else if t, ok := fileimport.StateType(value); ok && byType[t].ID != uuid.Nil {
					st, how = byType[t], "type"
				} else {
					unState.add(value)
				}
				u := stateUse[lv]
				if u == nil && len(stateUse) < maxImportValues {
					u = &ImportStateUse{Value: value, State: st.Name, How: how}
					stateUse[lv] = u
				}
				if u != nil {
					u.Rows++
				}
			}
			pl.state = st
			pl.stateOK = value != "" && how != "default"

			if pr, ok := fileimport.Priority(r.Priority); ok {
				pl.priority = int16(pr)
				pl.priorityOK = strings.TrimSpace(r.Priority) != ""
			} else {
				res.PriorityUnknown++
			}
			if d, ok := fileimport.DueDateOrder(r.DueDate, in.DateFormat); !ok {
				res.DueInvalid++
			} else if d != "" {
				if t, err := parseDueDate(d); err == nil {
					pl.due = t
				} else {
					res.DueInvalid++
				}
			}
			if e, ok := fileimport.Estimate(r.Estimate); !ok {
				res.EstimateInvalid++
			} else {
				pl.estimate = e
			}
			if a := strings.TrimSpace(r.Assignee); a != "" {
				la := strings.ToLower(a)
				if id, ok := userMap[la]; ok {
					pl.assignee = &id
				} else if id, ok := byMail[la]; ok {
					pl.assignee = &id
				} else if id, ok := byUser[la]; ok {
					pl.assignee = &id
				} else {
					unAssignee.add(a)
				}
				if pl.assignee != nil {
					res.Assigned++
				}
			}
			seenLabel := map[uuid.UUID]bool{}
			for _, l := range r.Labels {
				k := strings.ToLower(strings.TrimSpace(l))
				if k == "" {
					continue
				}
				if id, ok := labelIDs[k]; ok {
					if !seenLabel[id] {
						seenLabel[id] = true
						pl.labelIDs = append(pl.labelIDs, id)
					}
				} else {
					unLabel.add(strings.TrimSpace(l))
				}
			}
			if t := strings.ToLower(r.IssueType); t != "" {
				if id, ok := labelIDs[t]; ok && !seenLabel[id] && len(pl.labelIDs) < fileimport.MaxLabels {
					seenLabel[id] = true
					pl.labelIDs = append(pl.labelIDs, id)
				}
			}
			if len(pl.labelIDs) > 0 {
				res.Labelled++
			}
			if !pl.existing {
				// Dates and comments: create only (a skipped or updated row never gets a second copy).
				var inv int
				pl.created, pl.updated, inv = importTimes(r, in.DateFormat, clock)
				res.DatesInvalid += inv
				if pl.created != nil {
					res.DatesSet++
				}
				res.CommentsDropped += r.CommentsCut
				for _, c := range r.Comments {
					if commentTotal >= maxImportComments {
						res.CommentsDropped++
						continue
					}
					commentTotal++
					pc := planComment{created: clock}
					if t, ok := fileimport.Timestamp(c.Created, in.DateFormat); ok && !t.After(clock) {
						pc.created = t
					} else if strings.TrimSpace(c.Created) != "" {
						res.DatesInvalid++
					}
					body, prefix := c.Body, ""
					if a := strings.TrimSpace(c.Author); a != "" {
						la := strings.ToLower(a)
						if id, ok := userMap[la]; ok {
							pc.author = &id
						} else if id, ok := byMail[la]; ok {
							pc.author = &id
						} else if id, ok := byUser[la]; ok {
							pc.author = &id
						} else {
							unCommenter.add(a)
							short, _ := cutRunes(a, 100)
							prefix = short + " wrote:\n\n"
						}
					}
					body, bcut := cutRunes(body, maxCommentRunes-utf8.RuneCountInString(prefix))
					if bcut {
						res.CommentsCut++
					}
					pc.body = prefix + body
					pl.comments = append(pl.comments, pc)
				}
			}
			if pl.existing {
				updPlans = append(updPlans, pl)
			} else {
				plans = append(plans, pl)
			}
		}
		for _, u := range stateUse {
			res.States = append(res.States, *u)
		}
		sort.Slice(res.States, func(i, j int) bool { return res.States[i].Value < res.States[j].Value })

		// Pass 2: write. The rank lock first, then the counter row (the same
		// order as CreateIssue).
		// Lock order, always (decisions-T14 #10): the org parent lock, then the
		// rank lock, then the counter row. UpdateIssue takes the parent lock
		// first when it re-parents, so this order cannot deadlock with it.
		hasParents := false
		for _, pl := range plans {
			if pl.row.Parent != "" {
				hasParents = true
			}
		}
		if hasParents {
			if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('devops:issue-parents:' || $1::text, 0))`, org.ID); err != nil {
				return fmt.Errorf("parent lock: %w", err)
			}
		}
		if len(plans) > 0 || len(updPlans) > 0 {
			if err := rankLock(ctx, tx, team.ID); err != nil {
				return err
			}
		}
		perState := map[uuid.UUID]int{}
		for _, pl := range plans {
			perState[pl.state.ID]++
		}
		next := map[uuid.UUID]float64{} // the rank of the next row of a column, in file order
		for sid, n := range perState {
			top, err := topRank(ctx, q, org.ID, team.ID, sid)
			if err != nil {
				return err
			}
			next[sid] = top - 1024*float64(n-1)
		}
		now := s.now()
		var created []uuid.UUID
		for _, pl := range plans {
			number, err := q.NextIssueNumber(ctx, dbq.NextIssueNumberParams{OrgID: org.ID, TeamID: team.ID})
			if err != nil {
				return fmt.Errorf("next issue number: %w", err)
			}
			started, completed, canceled := stateTimestamps(pl.state.Type, now, nil, nil, nil)
			if err := holdActiveState(ctx, q, org.ID, pl.state.ID); err != nil {
				return err
			}
			row, err := q.InsertIssue(ctx, dbq.InsertIssueParams{
				OrgID: org.ID, TeamID: team.ID, Number: number, Title: pl.title, Description: pl.desc,
				StateID: pl.state.ID, Priority: pl.priority, Estimate: pl.estimate, AssigneeID: pl.assignee,
				CreatorID: &p.UserID, DueDate: pl.due, StartedAt: started, CompletedAt: completed, CanceledAt: canceled,
				SortOrder: next[pl.state.ID],
			})
			if err != nil {
				return fmt.Errorf("insert issue: %w", err)
			}
			next[pl.state.ID] += 1024
			pl.id = row.ID
			created = append(created, row.ID)
			for _, lid := range pl.labelIDs {
				if err := q.InsertIssueLabel(ctx, dbq.InsertIssueLabelParams{OrgID: org.ID, IssueID: row.ID, LabelID: lid}); err != nil {
					return fmt.Errorf("insert issue label: %w", err)
				}
			}
			if err := q.InsertStateChange(ctx, dbq.InsertStateChangeParams{
				OrgID: org.ID, IssueID: row.ID, ToStateID: pl.state.ID, ActorID: &p.UserID, Source: "import",
			}); err != nil {
				return fmt.Errorf("insert state change: %w", err)
			}
			if pl.row.ExternalID != "" {
				byExt[pl.row.ExternalID] = row.ID
				keys := []string{pl.row.ExternalID}
				for _, a := range pl.row.AltIDs {
					if claimAlt(a, row.ID) {
						keys = append(keys, a)
					}
				}
				for _, k := range keys {
					if err := q.FileImportUpsertMapping(ctx, dbq.FileImportUpsertMappingParams{OrgID: org.ID, Source: in.Source, SourceID: k, TargetID: row.ID}); err != nil {
						return fmt.Errorf("write mapping: %w", err)
					}
				}
			}
			res.Created++
		}

		// Update-existing (LAUN-384): rows whose issue is live and in THIS team
		// change only the fields the file filled in (an empty cell never clears
		// anything). Never team, number, parent, project, cycle or creator. A
		// label is added, never removed. No event, as the rest of the import.
		if len(updPlans) > 0 {
			if err := s.importUpdateExisting(ctx, q, org, p, team.ID, updPlans, all, &res); err != nil {
				return err
			}
		}

		// Parents of the new issues, after all rows exist. Edges that point at
		// the row itself or close a cycle are dropped.
		if hasParents {
			parentOf := map[uuid.UUID]uuid.UUID{}
			for _, pl := range plans {
				ref := pl.row.Parent
				if ref == "" {
					continue
				}
				pid, ok := byExt[ref]
				if !ok {
					if m, ok2 := known[ref]; ok2 && m.exists {
						pid, ok = m.id, true
					}
				}
				if !ok {
					res.ParentsUnresolved++
					continue
				}
				cyc := pid == pl.id
				for cur, n := pid, 0; !cyc && n < len(plans)+1; n++ {
					nx, has := parentOf[cur]
					if !has {
						break
					}
					if nx == pl.id {
						cyc = true
					}
					cur = nx
				}
				if cyc {
					res.ParentsDropped++
					continue
				}
				parentOf[pl.id] = pid
				if _, err := q.ImportSetIssueParent(ctx, dbq.ImportSetIssueParentParams{OrgID: org.ID, ID: pl.id, ParentID: &pid}); err != nil {
					return fmt.Errorf("set parent: %w", err)
				}
				res.ParentsOK++
			}
		}

		// LAUN-385: the file's times and comments, on the issues this run made.
		// After the parent pass, so nothing later bumps updated_at. No event,
		// no notification, no activity row (as the rest of the import).
		for _, pl := range plans {
			if pl.created != nil {
				if err := q.FileImportSetIssueDates(ctx, dbq.FileImportSetIssueDatesParams{OrgID: org.ID, ID: pl.id, CreatedAt: *pl.created, UpdatedAt: *pl.updated, ImportedAt: &now}); err != nil {
					return fmt.Errorf("set issue dates: %w", err)
				}
			}
			for _, c := range pl.comments {
				cid, err := uuid.NewV7()
				if err != nil {
					return fmt.Errorf("comment id: %w", err)
				}
				iid := pl.id
				if _, err := q.ImportUpsertComment(ctx, dbq.ImportUpsertCommentParams{
					ID: cid, OrgID: org.ID, IssueID: &iid, AuthorID: c.author, Body: c.body, CreatedAt: c.created, UpdatedAt: c.created,
				}); err != nil {
					return fmt.Errorf("insert comment: %w", err)
				}
				res.CommentsCreated++
			}
		}

		// Read back before the commit: every issue this run made must exist, and
		// every mapping it wrote must point at an existing issue. A failed
		// mapping write or a lost row makes the check fail and rolls back.
		v := &ImportVerify{Expected: len(created), Lines: []int{}}
		var mapKeys []string
		for _, pl := range plans {
			if pl.row.ExternalID != "" {
				mapKeys = append(mapKeys, pl.row.ExternalID)
			}
		}
		v.Expected += len(mapKeys)
		if len(created) > 0 {
			n, err := q.FileImportCountIssues(ctx, dbq.FileImportCountIssuesParams{OrgID: org.ID, Ids: created})
			if err != nil {
				return fmt.Errorf("verify: %w", err)
			}
			v.Found = int(n)
		}
		if len(mapKeys) > 0 {
			ms, err := q.FileImportListMappings(ctx, dbq.FileImportListMappingsParams{OrgID: org.ID, Source: in.Source, SourceIds: mapKeys})
			if err != nil {
				return fmt.Errorf("verify mappings: %w", err)
			}
			for _, m := range ms {
				if m.IssueExists {
					v.Found++
				}
			}
		}
		v.Missing = v.Expected - v.Found
		v.OK = v.Missing == 0
		res.Verify = v
		if !v.OK {
			return httpx.Errorf(409, httpx.CodeConflict, "the import check found a difference: nothing was written")
		}
		if in.Mode == FileImportDryRun {
			return errFileImportRollback
		}
		return nil
	})
	if err != nil && !errors.Is(err, errFileImportRollback) {
		if database.IsPgCode(err, "55P03") {
			e := httpx.Errorf(http.StatusServiceUnavailable, httpx.CodeOverloaded, "another import or change holds a lock: nothing was written; retry in a moment")
			e.RetryAfter = 5
			return FileImportResult{}, e
		}
		return FileImportResult{}, err
	}
	res.Committed = err == nil && in.Mode == FileImportRun
	return res, nil
}

func cutShort(s string) string {
	if len(s) > 40 {
		s = s[:40]
	}
	return strings.ToValidUTF8(s, "")
}

// importUpdateExisting applies update-existing rows (LAUN-384). The issue must
// be live, unarchived and in the target team: any other row is counted in
// UpdateRefused and never touched. Only fields the file filled in change.
func (s *Service) importUpdateExisting(ctx context.Context, q *dbq.Queries, org *auth.Org, p *auth.Principal,
	teamID uuid.UUID, plans []*importPlan, allStates []dbq.WorkflowState, res *FileImportResult) error {
	ids := make([]uuid.UUID, 0, len(plans))
	for _, pl := range plans {
		ids = append(ids, pl.id)
	}
	rows, err := q.FileImportGetIssues(ctx, dbq.FileImportGetIssuesParams{OrgID: org.ID, TeamID: teamID, Ids: ids})
	if err != nil {
		return fmt.Errorf("get issues: %w", err)
	}
	cur := map[uuid.UUID]dbq.Issue{}
	for _, r := range rows {
		cur[r.ID] = r
	}
	stateByID := map[uuid.UUID]dbq.WorkflowState{}
	for _, st := range allStates {
		stateByID[st.ID] = st
	}
	now := s.now()
	for _, pl := range plans {
		is, ok := cur[pl.id]
		if !ok {
			res.UpdateRefused++
			continue
		}
		r := pl.row
		next := is
		next.Title = pl.title
		if strings.TrimSpace(r.Description) != "" {
			next.Description = pl.desc
		}
		if pl.priorityOK {
			next.Priority = pl.priority
		}
		if pl.estimate != nil {
			next.Estimate = pl.estimate
		}
		if pl.due != nil {
			next.DueDate = pl.due
		}
		if pl.assignee != nil {
			next.AssigneeID = pl.assignee
		}
		stateChanged := pl.stateOK && pl.state.ID != is.StateID
		if stateChanged {
			if err := holdActiveState(ctx, q, org.ID, pl.state.ID); err != nil {
				return err
			}
			next.StateID = pl.state.ID
			next.StartedAt, next.CompletedAt, next.CanceledAt = stateTimestamps(pl.state.Type, now, is.StartedAt, is.CompletedAt, is.CanceledAt)
			top, err := topRank(ctx, q, org.ID, teamID, pl.state.ID)
			if err != nil {
				return err
			}
			next.SortOrder = top
		}
		labelAdded := false
		if len(pl.labelIDs) > 0 {
			have, err := q.ListIssueLabelIDs(ctx, dbq.ListIssueLabelIDsParams{OrgID: org.ID, IssueID: is.ID})
			if err != nil {
				return fmt.Errorf("list issue labels: %w", err)
			}
			hs := map[uuid.UUID]bool{}
			for _, h := range have {
				hs[h] = true
			}
			for _, lid := range pl.labelIDs {
				if !hs[lid] {
					if err := q.InsertIssueLabel(ctx, dbq.InsertIssueLabelParams{OrgID: org.ID, IssueID: is.ID, LabelID: lid}); err != nil {
						return fmt.Errorf("insert issue label: %w", err)
					}
					labelAdded = true
				}
			}
		}
		same := next.Title == is.Title && next.Description == is.Description && next.Priority == is.Priority &&
			eqPtr(next.Estimate, is.Estimate) && eqPtr(next.AssigneeID, is.AssigneeID) && eqDate(next.DueDate, is.DueDate) && !stateChanged
		if same && !labelAdded {
			res.Unchanged++
			continue
		}
		// A label-only change still bumps version and updated_at (the same row
		// write with the unchanged values), so a client that watches version sees it.
		if err := q.FileImportUpdateIssue(ctx, dbq.FileImportUpdateIssueParams{
			OrgID: org.ID, ID: is.ID, Title: next.Title, Description: next.Description, StateID: next.StateID,
			Priority: next.Priority, Estimate: next.Estimate, AssigneeID: next.AssigneeID, DueDate: next.DueDate,
			StartedAt: next.StartedAt, CompletedAt: next.CompletedAt, CanceledAt: next.CanceledAt, SortOrder: next.SortOrder,
		}); err != nil {
			return fmt.Errorf("update issue: %w", err)
		}
		if stateChanged {
			if err := q.InsertStateChange(ctx, dbq.InsertStateChangeParams{
				OrgID: org.ID, IssueID: is.ID, FromStateID: &is.StateID, ToStateID: pl.state.ID, ActorID: &p.UserID, Source: "import",
			}); err != nil {
				return fmt.Errorf("insert state change: %w", err)
			}
		}
		res.Updated++
	}
	return nil
}
