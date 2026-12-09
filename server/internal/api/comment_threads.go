package api

import (
	"net/http"

	"devops/internal/httpx"
	"devops/internal/tracker"
)

// Issue from a comment (LAUN-261, decisions-T60-comment-threads.md).

// createIssueFromComment: POST /comments/{comment}/issues, 201 with the issue.
func (s *Server) createIssueFromComment(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	id, err := pathUUID(r, "comment")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var in tracker.FromCommentInput
	if err := httpx.DecodeJSON(w, r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	is, err := s.svc.CreateIssueFromComment(r.Context(), o, p, id, in)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, is)
}
