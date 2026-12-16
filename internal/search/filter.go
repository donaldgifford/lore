package search

import (
	"strconv"
	"strings"
)

// Filters are built as strings in Meilisearch's filter syntax. A value
// from a person is always quoted and escaped; an id never needs to be.

// Quote is v as a double-quoted filter literal: a backslash and a quote
// inside it are escaped, so no value can close the literal early.
func Quote(v string) string {
	v = strings.ReplaceAll(v, `\`, `\\`)
	v = strings.ReplaceAll(v, `"`, `\"`)
	return `"` + v + `"`
}

// Eq is field = "value".
func Eq(field, value string) string { return field + " = " + Quote(value) }

// In is field IN [values], quoted.
func In(field string, values []string) string {
	q := make([]string, len(values))
	for i, v := range values {
		q[i] = Quote(v)
	}
	return field + " IN [" + strings.Join(q, ", ") + "]"
}

// InIDs is field IN [ids]. No ids matches nothing, as a visibility filter
// over no repositories must.
func InIDs(field string, ids []int64) string {
	if len(ids) == 0 {
		return field + " IN [-1]"
	}
	s := make([]string, len(ids))
	for i, id := range ids {
		s[i] = strconv.FormatInt(id, 10)
	}
	return field + " IN [" + strings.Join(s, ", ") + "]"
}

// Not negates a filter.
func Not(filter string) string { return "NOT (" + filter + ")" }

// And joins filters, leaving out empty ones; none is "".
func And(filters ...string) string { return join(" AND ", filters) }

// Or joins filters, leaving out empty ones; none is "".
func Or(filters ...string) string { return join(" OR ", filters) }

func join(op string, filters []string) string {
	parts := make([]string, 0, len(filters))
	for _, f := range filters {
		if f != "" {
			parts = append(parts, "("+f+")")
		}
	}
	if len(parts) == 1 {
		return strings.TrimSuffix(strings.TrimPrefix(parts[0], "("), ")")
	}
	return strings.Join(parts, op)
}
