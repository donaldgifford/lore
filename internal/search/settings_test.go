package search

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// fields are a document type's JSON names.
func fields(doc any) []string {
	typ := reflect.TypeOf(doc)
	out := make([]string, 0, typ.NumField())
	for i := range typ.NumField() {
		out = append(out, strings.Split(typ.Field(i).Tag.Get("json"), ",")[0])
	}
	return out
}

// TestSettings: the settings name only attributes the documents have,
// a setting on a field the document does not carry filters nothing.
func TestSettings(t *testing.T) {
	tests := []struct {
		index Index
		doc   any
	}{
		{Indexes()[0], ThreadDocument{}},
		{Indexes()[1], EntryDocument{}},
	}
	for _, tt := range tests {
		t.Run(tt.index.UID, func(t *testing.T) {
			s, have := tt.index.Settings, fields(tt.doc)
			for _, list := range [][]string{s.SearchableAttributes, s.FilterableAttributes, s.SortableAttributes, s.TypoTolerance.DisableOnAttributes} {
				for _, a := range list {
					if !slices.Contains(have, a) {
						t.Errorf("setting names %q, which a %T does not have", a, tt.doc)
					}
				}
			}
			if s.RankingRules[0] != "sort" {
				t.Errorf("ranking rules %v do not put sort first", s.RankingRules)
			}
			if s.Faceting.MaxValuesPerFacet <= 100 {
				t.Errorf("maxValuesPerFacet %d is not above the default", s.Faceting.MaxValuesPerFacet)
			}
			for _, f := range []string{"repo_id", "dirs", "paths"} {
				if !slices.Contains(s.FilterableAttributes, f) {
					t.Errorf("%s is not filterable", f)
				}
			}
		})
	}
	threads := Indexes()[0].Settings.SearchableAttributes
	if want := []string{"title", "labels", "paths", "body"}; !slices.Equal(threads, want) {
		t.Errorf("threads searches %v, want %v in that order", threads, want)
	}
	if _, err := json.Marshal(Indexes()); err != nil {
		t.Fatal(err)
	}
}
