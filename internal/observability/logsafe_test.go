package observability_test

import (
	"testing"

	"github.com/donaldgifford/lore/internal/observability"
)

func TestLogSafe(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		"acme/app":                  "acme/app",
		"a\nlevel=ERROR msg=forged": "alevel=ERROR msg=forged",
		"\r\nx\r":                   "x",
		"":                          "",
	} {
		if got := observability.LogSafe(in); got != want {
			t.Errorf("LogSafe(%q) = %q, want %q", in, got, want)
		}
	}
}
