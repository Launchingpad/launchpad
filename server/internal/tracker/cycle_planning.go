package tracker

import (
	"slices"

	"devops/internal/dbq"
	"devops/internal/httpx"
)

// weekendDays is the team's weekend as the API shows it: never null, sorted.
func weekendDays(in []int16) []int32 {
	out := make([]int32, 0, len(in))
	for _, d := range in {
		out = append(out, int32(d))
	}
	return out
}

// applyCyclePlanningInput applies the LAUN-363 team settings (decisions-T132)
// to the current row. It returns the update params (without org and team id)
// and the names of the fields that changed, never their values.
func applyCyclePlanningInput(cur dbq.Team, est httpx.Opt[int], lateHours httpx.Opt[int], weekend httpx.Opt[[]int]) (dbq.UpdateTeamCyclePlanningParams, []string, error) {
	out := dbq.UpdateTeamCyclePlanningParams{DefaultEstimate: cur.DefaultEstimate, CycleLateHours: cur.CycleLateHours, CycleWeekendDays: cur.CycleWeekendDays}
	var changes []string
	if est.Set {
		var v *int32
		if !est.Null {
			if est.V < 1 || est.V > 1000 {
				return out, nil, httpx.Invalid("defaultEstimate must be null (off) or 1-1000")
			}
			n := int32(est.V)
			v = &n
		}
		if (v == nil) != (cur.DefaultEstimate == nil) || (v != nil && *v != *cur.DefaultEstimate) {
			out.DefaultEstimate, changes = v, append(changes, "defaultEstimate")
		}
	}
	if lateHours.Set {
		if lateHours.V < 0 || lateHours.V > 168 {
			return out, nil, httpx.Invalid("cycleLateHours must be 0 (off) to 168")
		}
		if int32(lateHours.V) != cur.CycleLateHours {
			out.CycleLateHours, changes = int32(lateHours.V), append(changes, "cycleLateHours")
		}
	}
	if weekend.Set {
		if weekend.Null {
			return out, nil, httpx.Invalid("cycleWeekendDays must not be null")
		}
		days := make([]int16, 0, len(weekend.V))
		for _, d := range weekend.V {
			if d < 0 || d > 6 {
				return out, nil, httpx.Invalid("cycleWeekendDays are weekday numbers 0 (Sunday) to 6 (Saturday)")
			}
			if !slices.Contains(days, int16(d)) {
				days = append(days, int16(d))
			}
		}
		if len(days) > 6 {
			return out, nil, httpx.Invalid("cycleWeekendDays must leave at least one working day")
		}
		slices.Sort(days)
		if !slices.Equal(days, normDays(cur.CycleWeekendDays)) {
			out.CycleWeekendDays, changes = days, append(changes, "cycleWeekendDays")
		}
	}
	return out, changes, nil
}

func normDays(in []int16) []int16 {
	out := slices.Clone(in)
	slices.Sort(out)
	return slices.Compact(out)
}
