package store

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"github.com/donaldgifford/lore/internal/store/db"
)

// OutboxRow is one pending item of the outbox.
type OutboxRow struct {
	ID        int64
	Kind      OutboxKind
	DedupeKey string
	Payload   json.RawMessage
	// Attempts is how many times it has been claimed, this one included.
	Attempts int
	// CreatedAt is when the work was asked for.
	CreatedAt time.Time
	// Traceparent is the trace the work was asked for in, or "".
	Traceparent string
}

// DeliveryIDField is the payload field that names the delivery an outbox
// row came from, when one did.
const DeliveryIDField = "delivery_id"

// DeliveryID returns the delivery that asked for the row, or "" for work
// that did not come from a webhook.
func (r *OutboxRow) DeliveryID() string {
	var v struct {
		DeliveryID string `json:"delivery_id"`
	}
	if json.Unmarshal(r.Payload, &v) != nil {
		return ""
	}
	return v.DeliveryID
}

// outboxHold is how long a claim keeps an item from other drains. A
// drain that dies after claiming leaves its items to be offered again
// once the hold runs out.
const outboxHold = time.Minute

// DrainOutbox claims up to batch pending items, oldest first, and calls
// send for each. OutboxIndex items are not among them: IndexBatch claims
// those itself. An item send accepts is marked done; one it refuses
// stays pending and waits, longer each time, before it is offered again.
// It returns how many were sent.
//
// The claim commits before anything is sent. From then on a new item
// with the same key is a row of its own, so work asked for while an item
// is being handed on is never folded into the one already sent. Several
// drains can run at once: a claim skips what another holds. An item is
// handed on at least once, and in no promised order, so send must not
// mind a repeat.
func (w *Writer) DrainOutbox(
	ctx context.Context, batch int, send func(context.Context, *OutboxRow) error,
) (sent int, err error) {
	q := db.New(w.pool)
	rows, err := q.ClaimOutbox(ctx, db.ClaimOutboxParams{
		HoldSeconds: i32(int(outboxHold / time.Second)),
		Batch:       i32(batch),
	})
	if err != nil {
		return 0, fmt.Errorf("claim outbox: %w", err)
	}
	slices.SortFunc(rows, func(a, b db.ClaimOutboxRow) int { return cmp.Compare(a.ID, b.ID) })

	done := make([]int64, 0, len(rows))
	for i := range rows {
		row := OutboxRow{
			ID:        rows[i].ID,
			Kind:      OutboxKind(rows[i].Kind),
			DedupeKey: rows[i].DedupeKey,
			Payload:   rows[i].Payload,
			Attempts:  int(rows[i].Attempts),
			CreatedAt: rows[i].CreatedAt,
		}
		if tp := rows[i].Traceparent; tp != nil {
			row.Traceparent = *tp
		}
		if serr := send(ctx, &row); serr != nil {
			if err := q.FailOutbox(ctx, db.FailOutboxParams{LastError: serr.Error(), ID: row.ID}); err != nil {
				return len(done), fmt.Errorf("record outbox failure: %w", err)
			}
			continue
		}
		done = append(done, row.ID)
	}
	if len(done) > 0 {
		if err := q.CompleteOutbox(ctx, done); err != nil {
			return 0, fmt.Errorf("complete outbox: %w", err)
		}
	}
	return len(done), nil
}

// OutboxDepth is how many items are waiting to be handed on.
func (w *Writer) OutboxDepth(ctx context.Context) (int64, error) {
	n, err := db.New(w.pool).OutboxDepth(ctx)
	if err != nil {
		return 0, fmt.Errorf("count outbox: %w", err)
	}
	return n, nil
}

// DeleteDoneOutbox removes the items handed on before the cutoff. It
// returns how many it removed.
func (w *Writer) DeleteDoneOutbox(ctx context.Context, before time.Time) (int64, error) {
	n, err := db.New(w.pool).DeleteDoneOutbox(ctx, &before)
	if err != nil {
		return 0, fmt.Errorf("delete done outbox rows: %w", err)
	}
	return n, nil
}
