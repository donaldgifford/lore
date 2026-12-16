package searchtest

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestOnePin: the tests, the local stack and the chart run one
// Meilisearch. Renovate moves each pin; this keeps them moving together.
func TestOnePin(t *testing.T) {
	tag := Image[strings.LastIndex(Image, ":")+1:]
	for file, want := range map[string]string{
		"dev/compose.yaml":        "image: " + Image,
		"charts/lore/values.yaml": "depName=getmeili/meilisearch\n      tag: " + tag,
	} {
		raw, err := os.ReadFile(filepath.Join("..", "..", "..", file))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(raw), want) {
			t.Errorf("%s does not pin %s (tag %s)", file, Image, tag)
		}
	}
}
