package tracker

// SetInsightMaxRows lowers the row cap for a test and returns the restore func.
func SetInsightMaxRows(n int) func() {
	old := insightMaxRows
	insightMaxRows = n
	return func() { insightMaxRows = old }
}

// SetInsightCaps lowers the group and point caps for a test and returns the restore func.
func SetInsightCaps(cells, rollup, points int) func() {
	oc, or, op := insightMaxCells, insightMaxRollup, insightMaxPoints
	insightMaxCells, insightMaxRollup, insightMaxPoints = cells, rollup, points
	return func() { insightMaxCells, insightMaxRollup, insightMaxPoints = oc, or, op }
}
