package store

import (
	"encoding/json"
	"testing"
)

func TestOutboxPayloadCarriesTheDelivery(t *testing.T) {
	ref := ThreadRef{InstallationID: 7, RepoID: 1, Owner: "acme", Repo: "api", Number: 2}
	tests := []struct {
		name       string
		deliveryID string
	}{
		{name: "from a delivery", deliveryID: "g-1"},
		{name: "from a sync", deliveryID: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b, err := outboxPayload(ref, tt.deliveryID)
			if err != nil {
				t.Fatal(err)
			}
			var got ThreadRef
			if err := json.Unmarshal(b, &got); err != nil || got != ref {
				t.Errorf("payload decodes to %+v (%v), want %+v", got, err, ref)
			}
			row := OutboxRow{Payload: b}
			if id := row.DeliveryID(); id != tt.deliveryID {
				t.Errorf("DeliveryID() = %q, want %q", id, tt.deliveryID)
			}
		})
	}
}
