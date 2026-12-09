package api

import (
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"devops/internal/httpx"
	"devops/internal/tracker"
)

// Emoji reactions (LAUN-260, decisions-T48-reactions.md). A POST adds the
// caller's reaction (a repeat changes nothing); a DELETE removes it, the emoji
// in the query. Both answer 200 with the target's reaction groups.

// reactionInput is the POST body.
type reactionInput struct {
	Emoji string `json:"emoji"`
}

// reactionTargetFn reacts on the target the request names.
type reactionTargetFn func(r *http.Request, add bool, emoji string) ([]tracker.ReactionGroup, error)

func (s *Server) reactHandler(add bool, target reactionTargetFn) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var emoji string
		if add {
			var in reactionInput
			if err := httpx.DecodeJSON(w, r, &in); err != nil {
				s.fail(w, r, err)
				return
			}
			emoji = in.Emoji
		} else {
			emoji = r.URL.Query().Get("emoji")
		}
		groups, err := target(r, add, emoji)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		httpx.WriteJSON(w, http.StatusOK, groups)
	}
}

func (s *Server) issueReactions(add bool) http.HandlerFunc {
	return s.reactHandler(add, func(r *http.Request, add bool, emoji string) ([]tracker.ReactionGroup, error) {
		o, p := ctxOrgPrincipal(r)
		return s.svc.ReactToIssue(r.Context(), o, p, add, chi.URLParam(r, "issue"), emoji)
	})
}

func (s *Server) commentReactions(add bool) http.HandlerFunc {
	return s.reactHandler(add, func(r *http.Request, add bool, emoji string) ([]tracker.ReactionGroup, error) {
		o, p := ctxOrgPrincipal(r)
		id, err := pathUUID(r, "comment")
		if err != nil {
			return nil, err
		}
		return s.svc.ReactToComment(r.Context(), o, p, add, id, emoji)
	})
}

func (s *Server) projectUpdateReactions(add bool) http.HandlerFunc {
	return s.reactHandler(add, func(r *http.Request, add bool, emoji string) ([]tracker.ReactionGroup, error) {
		o, p := ctxOrgPrincipal(r)
		var ids [2]uuid.UUID
		for i, name := range []string{"project", "update"} {
			id, err := pathUUID(r, name)
			if err != nil {
				return nil, err
			}
			ids[i] = id
		}
		return s.svc.ReactToProjectUpdate(r.Context(), o, p, add, ids[0], ids[1], emoji)
	})
}
