package store

import "testing"

func TestQueryName(t *testing.T) {
	tests := []struct{ sql, want string }{
		{"-- name: ListView :many\nSELECT 1", "ListView"},
		{"  select id from threads where repo_id = $1", "SELECT"},
		{"BEGIN", "BEGIN"},
	}
	for _, tt := range tests {
		if got := queryName(tt.sql); got != tt.want {
			t.Errorf("queryName(%q) = %q, want %q", tt.sql, got, tt.want)
		}
	}
}
