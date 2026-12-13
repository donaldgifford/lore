package store_test

import (
	"os"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/donaldgifford/lore/internal/store"
)

// makesSets is the one Reader method that does not take a RepoSet: it is
// how one is made.
const makesSets = "RepoSet"

// TestReaderTakesARepoSet is the guard behind ADR-0004: nothing can be
// read through a Reader without saying whose repositories to read from.
// A new method that forgets the set fails here.
func TestReaderTakesARepoSet(t *testing.T) {
	set := reflect.TypeFor[store.RepoSet]()
	reader := reflect.TypeFor[*store.Reader]()
	if reader.NumMethod() < 2 {
		t.Fatalf("Reader has %d exported methods: the guard is looking at the wrong type", reader.NumMethod())
	}
	for m := range reader.Methods() {
		if m.Name == makesSets {
			continue
		}
		// In(0) is the receiver and In(1) the context.
		if m.Type.NumIn() < 3 || m.Type.In(2) != set {
			t.Errorf("Reader.%s does not take a RepoSet as its first argument after the context", m.Name)
		}
	}
}

// TestReadQueriesFilterOnTheSet checks the other half: every query in
// queries/read.sql other than the one that makes the set filters on
// @allowed.
func TestReadQueriesFilterOnTheSet(t *testing.T) {
	raw, err := os.ReadFile("queries/read.sql")
	if err != nil {
		t.Fatal(err)
	}
	name := regexp.MustCompile(`(?m)^-- name: (\w+) `)
	marks := name.FindAllStringSubmatchIndex(string(raw), -1)
	if len(marks) < 2 {
		t.Fatalf("found %d queries in queries/read.sql: the guard is not reading it right", len(marks))
	}
	for i, mark := range marks {
		end := len(raw)
		if i+1 < len(marks) {
			end = marks[i+1][0]
		}
		query, body := string(raw[mark[2]:mark[3]]), string(raw[mark[1]:end])
		if query == "VisibleRepoIDs" {
			continue
		}
		if !strings.Contains(body, "@allowed") {
			t.Errorf("query %s does not filter on @allowed", query)
		}
	}
}
