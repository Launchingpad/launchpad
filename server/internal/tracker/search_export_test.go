package tracker

// SearchVecForTest gives the index expression of a kind to the external test.
func SearchVecForTest(kind, alias string) string {
	switch kind {
	case "issue":
		return searchVec(searchIssueVec, alias)
	case "project":
		return searchVec(searchProjectVec, alias)
	case "document":
		return searchVec(searchDocumentVec, alias)
	}
	return searchVec(searchCommentVec, alias)
}
