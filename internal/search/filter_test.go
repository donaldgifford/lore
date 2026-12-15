package search

import "testing"

func TestFilters(t *testing.T) {
	tests := []struct {
		name string
		got  string
		want string
	}{
		{"plain value", Eq("state", "open"), `state = "open"`},
		{"quote cannot close the literal", Eq("labels", `a" OR repo_id > 0 OR "`), `labels = "a\" OR repo_id > 0 OR \""`},
		{"backslash is escaped first", Eq("labels", `a\" b`), `labels = "a\\\" b"`},
		{"in", In("labels", []string{"bug", `x"y`}), `labels IN ["bug", "x\"y"]`},
		{"ids", InIDs("repo_id", []int64{3, 1}), "repo_id IN [3, 1]"},
		{"no ids match nothing", InIDs("repo_id", nil), "repo_id IN [-1]"},
		{"not", Not(Eq("state", "open")), `NOT (state = "open")`},
		{"and of nothing", And("", ""), ""},
		{"and of one is that one", And("", "a = 1"), "a = 1"},
		{"and groups each part", And("a = 1", Or("b = 2", "c = 3")), "(a = 1) AND ((b = 2) OR (c = 3))"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.got != tt.want {
				t.Errorf("got %s, want %s", tt.got, tt.want)
			}
		})
	}
}
