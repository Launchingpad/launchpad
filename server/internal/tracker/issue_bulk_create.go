package tracker

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"devops/internal/auth"
	"devops/internal/database"
	"devops/internal/httpx"
)

// MaxBulkCreateIssues caps the issues of one bulk create (LAUN-267,
// decisions-T72-bulk-create.md #2).
const MaxBulkCreateIssues = 50

// BulkCreateItem is one issue of a bulk create: what differs per issue.
type BulkCreateItem struct {
	Title       string `json:"title"`
	Description string `json:"description"`
	// ParentIndex makes the issue a sub-issue of an EARLIER item of the same
	// request (0-based). It wins over the shared Parent.
	ParentIndex *int `json:"parentIndex"`
}

// BulkCreateInput is the POST /issues/bulk-create body: the shared
// properties (the same fields, with the same meaning, as CreateIssueInput) and
// the list of issues. Every issue is in the one team.
type BulkCreateInput struct {
	Team        string           `json:"team"` // key or id
	State       string           `json:"state"`
	Priority    *int             `json:"priority"`
	Estimate    *int32           `json:"estimate"`
	Assignee    string           `json:"assignee"`
	Labels      []string         `json:"labels"`
	Parent      string           `json:"parent"` // the shared parent: identifier or id
	ProjectID   *uuid.UUID       `json:"projectId"`
	MilestoneID *uuid.UUID       `json:"milestoneId"`
	CycleID     *uuid.UUID       `json:"cycleId"`
	DueDate     string           `json:"dueDate"`
	Issues      []BulkCreateItem `json:"issues"`
}

// BulkCreateResult is the answer: the new issues, in request order.
type BulkCreateResult struct {
	Items []Issue `json:"items"`
}

// BulkCreateIssues creates several issues of one team in ONE transaction:
// all are made or none. Each issue goes through insertIssue, the code of the
// single create, so the checks, the numbering, the state history and the
// issue.created event (one per issue, the last statement of each insert) are
// those of POST /issues. The first bad item refuses the whole request, and the
// message names its position.
func (s *Service) BulkCreateIssues(ctx context.Context, org *auth.Org, p *auth.Principal, in BulkCreateInput) (BulkCreateResult, error) {
	if len(in.Issues) == 0 {
		return BulkCreateResult{}, httpx.Invalid("issues must hold at least one issue")
	}
	if len(in.Issues) > MaxBulkCreateIssues {
		return BulkCreateResult{}, httpx.Invalid("issues holds at most %d issues", MaxBulkCreateIssues)
	}
	if strings.TrimSpace(in.Team) == "" {
		return BulkCreateResult{}, httpx.Invalid("team is required")
	}
	priority := int16(0)
	var err error
	if in.Priority != nil {
		if priority, err = validatePriority(*in.Priority); err != nil {
			return BulkCreateResult{}, err
		}
	}
	if err := validateEstimate(in.Estimate); err != nil {
		return BulkCreateResult{}, err
	}
	var due *time.Time
	if in.DueDate != "" {
		if due, err = parseDueDate(in.DueDate); err != nil {
			return BulkCreateResult{}, err
		}
	}
	titles := make([]string, len(in.Issues))
	for i, it := range in.Issues {
		if titles[i], err = validateTitle(it.Title); err != nil {
			return BulkCreateResult{}, itemError(i, err)
		}
		if err := validateDescription(it.Description); err != nil {
			return BulkCreateResult{}, itemError(i, err)
		}
		if it.ParentIndex != nil && (*it.ParentIndex < 0 || *it.ParentIndex >= i) {
			return BulkCreateResult{}, httpx.Invalid("issues[%d] (item %d): parentIndex must name an earlier issue", i, i+1)
		}
	}

	ids := make([]uuid.UUID, len(in.Issues))
	var firstRank float64
	err = database.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		for i, it := range in.Issues {
			one := CreateIssueInput{
				Team: in.Team, Title: titles[i], Description: it.Description, State: in.State, Priority: in.Priority,
				Estimate: in.Estimate, Assignee: in.Assignee, Labels: in.Labels, Parent: in.Parent,
				ProjectID: in.ProjectID, MilestoneID: in.MilestoneID, CycleID: in.CycleID, DueDate: in.DueDate,
			}
			if it.ParentIndex != nil {
				one.Parent = ids[*it.ParentIndex].String()
			}
			plan := rankPlan{shift: -rankStep * float64(len(in.Issues)-1)}
			if i > 0 {
				r := firstRank + rankStep*float64(i)
				plan = rankPlan{fixed: &r}
			}
			if s.afterBulkInsert != nil && i > 0 {
				if err := s.afterBulkInsert(i); err != nil {
					return itemError(i, err)
				}
			}
			id, rank, err := s.insertIssue(ctx, tx, org, p, one, titles[i], priority, due, plan)
			if err != nil {
				return itemError(i, err)
			}
			if i == 0 {
				firstRank = rank
			}
			ids[i] = id
		}
		return nil
	})
	if err != nil {
		return BulkCreateResult{}, err
	}
	out := BulkCreateResult{Items: make([]Issue, 0, len(ids))}
	for _, id := range ids {
		is, err := s.getIssueByID(ctx, org, p, id, Includes{})
		if err != nil {
			return BulkCreateResult{}, err
		}
		out.Items = append(out.Items, is)
	}
	return out, nil
}

// itemError puts the position of the item in front of an API error; other
// errors (a database failure) pass unchanged, so they stay 500.
func itemError(i int, err error) error {
	var apiErr *httpx.Error
	if errors.As(err, &apiErr) {
		return httpx.Errorf(apiErr.Status, apiErr.Code, "issues[%d] (item %d): %s", i, i+1, apiErr.Msg)
	}
	return err
}
