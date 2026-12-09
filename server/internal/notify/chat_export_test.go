package notify

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"devops/internal/database"
	"devops/internal/dbq"
)

// ChatBodyForTest exposes the post body builder to the external tests.
func ChatBodyForTest(kind string, m ChatMessage) ([]byte, error) { return m.body(kind) }

// CountWebhookDeadForTest runs the dead-delivery count of the webhook sender in
// its own transaction, so tests can race it.
func CountWebhookDeadForTest(ctx context.Context, pool *pgxpool.Pool, org, id uuid.UUID, stamp time.Time) (bool, error) {
	var off bool
	err := database.InTx(ctx, pool, func(tx pgx.Tx) error {
		var err error
		off, err = countDeadDelivery(ctx, dbq.New(tx), org, id, stamp)
		return err
	})
	return off, err
}
