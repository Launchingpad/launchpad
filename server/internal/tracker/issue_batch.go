package tracker

import (
	"context"
	"errors"
	"log/slog"

	"github.com/google/uuid"

	"devops/internal/auth"
	"devops/internal/httpx"
)

// MaxBatchIssues caps the issues of one bulk update (LAUN-345).
const MaxBatchIssues = 100

// Batch result statuses.
const (
	BatchUpdated = "updated"
	BatchFailed  = "failed"
)

// BatchChanges are the fields one bulk update sets on every named issue.
// They are the same fields, with the same meaning, as UpdateIssueInput:
// absent is left alone, null clears a nullable field.
type BatchChanges struct {
	State        httpx.Opt[string]    `json:"state"`
	Priority     httpx.Opt[int]       `json:"priority"`
	Assignee     httpx.Opt[string]    `json:"assignee"`
	Delegate     httpx.Opt[string]    `json:"delegate"`
	CycleID      httpx.Opt[uuid.UUID] `json:"cycleId"`
	Labels       httpx.Opt[[]string]  `json:"labels"` // replaces the set
	AddLabels    []string             `json:"addLabels"`
	RemoveLabels []string             `json:"removeLabels"`
}

// BatchUpdateInput is the POST /issues/bulk-update body.
type BatchUpdateInput struct {
	Issues  []string     `json:"issues"` // identifiers or ids, 1 to MaxBatchIssues
	Changes BatchChanges `json:"changes"`
}

// BatchIssueResult is the answer for one issue of a bulk update, in request order.
type BatchIssueResult struct {
	Ref    string `json:"ref"` // the reference as the caller sent it
	Status string `json:"status"`
	Issue  *Issue `json:"issue,omitempty"`
	Error  string `json:"error,omitempty"`
	Code   string `json:"code,omitempty"`
}

// BatchUpdateResult is the answer of a bulk update.
type BatchUpdateResult struct {
	Items []BatchIssueResult `json:"items"`
}

// update is the single-issue input the batch applies to each issue.
func (c BatchChanges) update() UpdateIssueInput {
	return UpdateIssueInput{State: c.State, Priority: c.Priority, Assignee: c.Assignee, Delegate: c.Delegate, CycleID: c.CycleID,
		Labels: c.Labels, AddLabels: c.AddLabels, RemoveLabels: c.RemoveLabels}
}

func (c BatchChanges) empty() bool {
	return !c.State.Set && !c.Priority.Set && !c.Assignee.Set && !c.Delegate.Set && !c.CycleID.Set && !c.Labels.Set &&
		len(c.AddLabels) == 0 && len(c.RemoveLabels) == 0
}

// BatchUpdateIssues applies one set of changes to several issues. Each issue
// goes through UpdateIssue, in its own transaction, so the permission and
// team-access checks, the version bump, the state history and the
// issue.updated event are those of PATCH /issues/{issue}. One issue that
// fails leaves the others alone; the answer says per issue what happened.
// A malformed request (no issues, too many, no change) is refused whole.
func (s *Service) BatchUpdateIssues(ctx context.Context, org *auth.Org, p *auth.Principal, in BatchUpdateInput) (BatchUpdateResult, error) {
	if len(in.Issues) == 0 {
		return BatchUpdateResult{}, httpx.Invalid("issues must name at least one issue")
	}
	if len(in.Issues) > MaxBatchIssues {
		return BatchUpdateResult{}, httpx.Invalid("issues holds at most %d issues", MaxBatchIssues)
	}
	for _, ref := range in.Issues {
		if ref == "" {
			return BatchUpdateResult{}, httpx.Invalid("issues must not hold an empty reference")
		}
	}
	if in.Changes.empty() {
		return BatchUpdateResult{}, httpx.Invalid("changes must set at least one field")
	}
	if in.Changes.Priority.Set && in.Changes.Priority.Null {
		return BatchUpdateResult{}, httpx.Invalid("priority cannot be null; use 0 for no priority")
	}
	upd := in.Changes.update()
	if upd.Labels.Set && (len(upd.AddLabels) > 0 || len(upd.RemoveLabels) > 0) {
		return BatchUpdateResult{}, httpx.Invalid("use labels, or addLabels/removeLabels, not both")
	}
	out := BatchUpdateResult{Items: make([]BatchIssueResult, 0, len(in.Issues))}
	for _, ref := range in.Issues {
		if err := ctx.Err(); err != nil {
			return BatchUpdateResult{}, err
		}
		is, err := s.UpdateIssue(ctx, org, p, ref, upd)
		var apiErr *httpx.Error
		switch {
		case err == nil:
			out.Items = append(out.Items, BatchIssueResult{Ref: ref, Status: BatchUpdated, Issue: &is})
		case errors.As(err, &apiErr):
			out.Items = append(out.Items, BatchIssueResult{Ref: ref, Status: BatchFailed, Error: apiErr.Msg, Code: string(apiErr.Code)})
		default:
			if ctx.Err() != nil {
				return BatchUpdateResult{}, ctx.Err()
			}
			// Never send the detail; the log has it.
			slog.ErrorContext(ctx, "bulk update: issue failed", "err", err)
			out.Items = append(out.Items, BatchIssueResult{Ref: ref, Status: BatchFailed, Error: "internal error", Code: string(httpx.CodeInternal)})
		}
	}
	return out, nil
}
