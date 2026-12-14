package observability

import "strings"

// lineBreaks removes the characters that would start a new log line.
var lineBreaks = strings.NewReplacer("\n", "", "\r", "")

// LogSafe strips line breaks from a value a client supplied, before it
// goes into a log record. The JSON handler escapes them already; this
// keeps the record one line for any handler, and tells code scanning
// the value is clean.
func LogSafe(s string) string { return lineBreaks.Replace(s) }
