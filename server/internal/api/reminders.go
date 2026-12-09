package api

import (
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"devops/internal/httpx"
	"devops/internal/notify"
)

// Reminders (LAUN-293, decisions-T86-snooze-reminders.md): a member's own
// reminder on an issue, a project or a document. Own rows only; an agent token
// gets 403 (refuseAgents); no change-feed event. The item is resolved with the
// caller's team access first: a hidden or other-org item is 404.

func (s *Server) listReminders(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	list, err := s.notify.ListReminders(r.Context(), o, p.UserID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, list)
}

func (s *Server) deleteReminder(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	id, err := pathUUID(r, "reminder")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if err := s.notify.DeleteReminder(r.Context(), o, p.UserID, id); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// putReminder sets the caller's reminder on the item resolve names.
func (s *Server) putReminder(targetType string, resolve func(r *http.Request) (uuid.UUID, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		o, p := ctxOrgPrincipal(r)
		var in notify.ReminderInput
		if err := httpx.DecodeJSON(w, r, &in); err != nil {
			s.fail(w, r, err)
			return
		}
		id, err := resolve(r)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		rem, err := s.notify.SetReminder(r.Context(), o, p.UserID, targetType, id, in)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		httpx.WriteJSON(w, http.StatusOK, rem)
	}
}

func (s *Server) putIssueReminder() http.HandlerFunc {
	return s.putReminder(notify.ReminderIssue, func(r *http.Request) (uuid.UUID, error) {
		o, _ := ctxOrgPrincipal(r)
		return s.svc.ResolveIssueID(r.Context(), o, chi.URLParam(r, "issue"))
	})
}

func (s *Server) putProjectReminder() http.HandlerFunc {
	return s.putReminder(notify.ReminderProject, func(r *http.Request) (uuid.UUID, error) {
		o, _ := ctxOrgPrincipal(r)
		id, err := pathUUID(r, "project")
		if err != nil {
			return uuid.Nil, err
		}
		pr, err := s.svc.GetProject(r.Context(), o, id)
		return pr.ID, err
	})
}

func (s *Server) putDocumentReminder() http.HandlerFunc {
	return s.putReminder(notify.ReminderDocument, func(r *http.Request) (uuid.UUID, error) {
		o, _ := ctxOrgPrincipal(r)
		d, err := s.svc.GetDocument(r.Context(), o, chi.URLParam(r, "document"))
		return d.ID, err
	})
}
