package notify

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"devops/internal/database"
	"devops/internal/dbq"
)

// Document subscriptions (LAUN-395, docs/internal/decisions-T134-document-subscriptions.md).
//
// The subscribe bell on a document: a member's own row. It makes no event and
// the routes refuse agents. The caller resolves the document with their own
// team access first (a hidden document is 404), so these methods take an id
// that is already visible.

// DocumentSubscription is GET/PUT /documents/{document}/subscription.
type DocumentSubscription struct {
	Subscribed bool `json:"subscribed"`
}

// GetDocumentSubscription reads the caller's bell state of a document.
func (s *Service) GetDocumentSubscription(ctx context.Context, orgID, userID, documentID uuid.UUID) (DocumentSubscription, error) {
	_, err := s.q.GetDocumentSubscription(ctx, dbq.GetDocumentSubscriptionParams{OrgID: orgID, DocumentID: documentID, UserID: userID})
	if errors.Is(err, pgx.ErrNoRows) {
		return DocumentSubscription{}, nil
	}
	if err != nil {
		return DocumentSubscription{}, fmt.Errorf("read document subscription: %w", err)
	}
	return DocumentSubscription{Subscribed: true}, nil
}

// SubscribeDocument stores the caller's row. A repeat changes nothing.
func (s *Service) SubscribeDocument(ctx context.Context, orgID, userID, documentID uuid.UUID) (DocumentSubscription, error) {
	err := database.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		if err := s.q.WithTx(tx).InsertDocumentSubscription(ctx, dbq.InsertDocumentSubscriptionParams{OrgID: orgID, DocumentID: documentID, UserID: userID}); err != nil {
			return fmt.Errorf("insert document subscription: %w", err)
		}
		return nil
	})
	if err != nil {
		return DocumentSubscription{}, err
	}
	return DocumentSubscription{Subscribed: true}, nil
}

// UnsubscribeDocument removes the caller's row. A repeat is a no-op.
func (s *Service) UnsubscribeDocument(ctx context.Context, orgID, userID, documentID uuid.UUID) error {
	if err := s.q.DeleteDocumentSubscription(ctx, dbq.DeleteDocumentSubscriptionParams{OrgID: orgID, DocumentID: documentID, UserID: userID}); err != nil {
		return fmt.Errorf("delete document subscription: %w", err)
	}
	return nil
}
