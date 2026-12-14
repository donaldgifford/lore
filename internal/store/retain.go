package store

import (
	"context"
	"fmt"
	"time"

	"github.com/donaldgifford/lore/internal/store/db"
)

// TrimEvents removes the payloads of events recorded before the cutoff
// that a later event has replaced: an older snapshot of a thread, an
// earlier version of a comment, an observation that was already stale
// when it arrived. The rows stay, so the log still says what was learned
// and when. It returns how many it trimmed.
//
// The newest applied event for each state is never trimmed, and neither
// is an event that records a change rather than a state, so a rebuild
// after trimming produces the same projections.
func (w *Writer) TrimEvents(ctx context.Context, before time.Time) (int64, error) {
	n, err := db.New(w.pool).TrimSupersededEvents(ctx, before)
	if err != nil {
		return 0, fmt.Errorf("trim events before %s: %w", before.Format(time.RFC3339), err)
	}
	return n, nil
}

// DeleteDeliveries removes the deliveries received before the cutoff,
// with the bodies GitHub sent. The events they produced stay, and their
// keys still make a redelivery a no-op. It returns how many it removed.
func (w *Writer) DeleteDeliveries(ctx context.Context, before time.Time) (int64, error) {
	n, err := db.New(w.pool).DeleteDeliveriesBefore(ctx, before)
	if err != nil {
		return 0, fmt.Errorf("delete deliveries before %s: %w", before.Format(time.RFC3339), err)
	}
	return n, nil
}
