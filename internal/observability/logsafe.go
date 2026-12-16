package observability

import "strings"

// LogSafe strips line breaks from a value a client supplied, before it
// goes into a log record. The JSON handler escapes them already; this
// keeps the record one line for any handler, and tells code scanning
// the value is clean: it recognises strings.ReplaceAll of each line
// break as a sanitiser, and not a strings.Replacer.
func LogSafe(s string) string {
	s = strings.ReplaceAll(s, "\n", "")
	return strings.ReplaceAll(s, "\r", "")
}
