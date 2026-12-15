package tokens

import (
	"errors"
	"fmt"
	"testing"

	"github.com/donaldgifford/lore/internal/store"
)

func TestRefreshResult(t *testing.T) {
	tests := []struct {
		name string
		next *store.TokenRow
		err  error
		want string
	}{
		{name: "a new pair", next: new(store.TokenRow), want: RefreshRefreshed},
		{name: "another caller had refreshed", want: RefreshRaced},
		{name: "the grant is gone", err: fmt.Errorf("%w: github refused the refresh token", errSpent), want: RefreshSpent},
		{name: "github is down", err: errors.New("timeout"), want: RefreshFailed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := refreshResult(tt.next, tt.err); got != tt.want {
				t.Errorf("refreshResult() = %s, want %s", got, tt.want)
			}
		})
	}
}
