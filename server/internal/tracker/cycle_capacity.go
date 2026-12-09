package tracker

import (
	"math"
	"time"

	"github.com/google/uuid"

	"context"
	"devops/internal/auth"
	"devops/internal/dbq"
)

// Cycle capacity (docs/internal/decisions-T78-cycle-capacity.md): a computed,
// read-only answer to "does the planned load fit the team's recent velocity".
// No table, no event.

// CapacityHistory is how many completed cycles make the velocity.
const CapacityHistory = 3

// Capacity verdicts and statuses.
const (
	CapacityFits    = "fits"
	CapacityOver    = "over"
	CapacityUnknown = "unknown"

	CapacityUnitPoints = "points"
	CapacityUnitIssues = "issues"
)

// CycleCapacity is the body of GET /cycles/{cycle}/capacity.
type CycleCapacity struct {
	CycleID uuid.UUID `json:"cycleId"`
	// Status is upcoming, active or completed, from the injected clock.
	Status string `json:"status"`
	// Unit is points (estimates) or issues (a team with no estimates).
	Unit string `json:"unit"`
	// Planned is the load of the cycle in Unit.
	Planned int64 `json:"planned"`
	// Velocity is the average completed load of the last HistoryCycles
	// completed cycles; null when there are none.
	Velocity *float64 `json:"velocity"`
	// HistoryCycles is how many completed cycles went into Velocity (0 to 3).
	HistoryCycles int `json:"historyCycles"`
	// Remaining is Velocity - Planned (negative when over); null with no velocity.
	Remaining *float64 `json:"remaining"`
	// Verdict is fits, over or unknown (no history, or a completed cycle).
	Verdict string `json:"verdict"`
}

func round1(f float64) float64 { return math.Round(f*10) / 10 }

// computeCapacity is the pure part: the query row and the clock in, the
// answer out. Equal to the velocity fits.
func computeCapacity(id uuid.UUID, r dbq.GetCycleCapacityRow, now time.Time) CycleCapacity {
	out := CycleCapacity{CycleID: id, HistoryCycles: int(r.HistoryCycles), Verdict: CapacityUnknown}
	switch {
	case r.CompletedAt != nil:
		out.Status = "completed"
	case now.Before(r.StartsAt):
		out.Status = "upcoming"
	case now.Before(r.EndsAt):
		out.Status = "active"
	default:
		out.Status = "completed" // ended, waiting for the job's rollover
	}
	var planned, hist int64
	if r.PlannedPoints > 0 && (r.HistoryCycles == 0 || r.HistoryPoints > 0) {
		out.Unit, planned, hist = CapacityUnitPoints, r.PlannedPoints, r.HistoryPoints
	} else {
		out.Unit, planned, hist = CapacityUnitIssues, r.PlannedCount, r.HistoryCount
	}
	out.Planned = planned
	if r.HistoryCycles == 0 {
		return out
	}
	n := r.HistoryCycles
	avg := round1(float64(hist) / float64(n))
	rem := round1(float64(hist)/float64(n) - float64(planned))
	out.Velocity, out.Remaining = &avg, &rem
	if out.Status == "completed" {
		return out
	}
	if planned*n <= hist { // exact: no rounding at the boundary
		out.Verdict = CapacityFits
	} else {
		out.Verdict = CapacityOver
	}
	return out
}

// CycleCapacity answers for one cycle. A hidden or other-org cycle is 404.
func (s *Service) CycleCapacity(ctx context.Context, org *auth.Org, id uuid.UUID) (CycleCapacity, error) {
	id, err := s.cyclePathID(ctx, org, id)
	if err != nil {
		return CycleCapacity{}, err
	}
	scopeAll, scopeIDs := org.Access.Args()
	row, err := s.q.GetCycleCapacity(ctx, dbq.GetCycleCapacityParams{
		OrgID: org.ID, ID: id, AllTeams: scopeAll, TeamIds: scopeIDs, HistoryN: CapacityHistory,
	})
	if err != nil {
		return CycleCapacity{}, notFound(err, "cycle")
	}
	return computeCapacity(id, row, s.now()), nil
}
