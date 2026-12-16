package observability

// Field names shared by log lines and span attributes in every role. The
// BFF uses the same strings (ui/server/log.ts). A name a person could
// read as theirs never appears here: no login, no repository or owner
// name, no query text.
const (
	// FieldRequestID is the X-Request-Id of an API request.
	FieldRequestID = "request_id"
	// FieldDeliveryID is the X-GitHub-Delivery of a webhook delivery, and
	// of the first delivery a sync answers.
	FieldDeliveryID = "delivery_id"
	// FieldDeliveries is how many hints one sync answered.
	FieldDeliveries = "deliveries"
	// FieldEvent is a webhook's event name.
	FieldEvent = "event"
	// FieldAction is a webhook payload's action.
	FieldAction = "action"
	// FieldApp is the name of the app block in lore.hcl.
	FieldApp = "app"
	// FieldInstallationID is a GitHub App installation id.
	FieldInstallationID = "installation_id"
	// FieldRepoID is a repository's numeric GitHub id.
	FieldRepoID = "repo_id"
	// FieldNumber is a pull request's or issue's number.
	FieldNumber = "number"
	// FieldUserID is the signed-in person's numeric GitHub id.
	FieldUserID = "user_id"
	// FieldOutcome is how a delivery, an action or a sync ended.
	FieldOutcome = "outcome"
	// FieldMethod is an HTTP method.
	FieldMethod = "method"
	// FieldRoute is the route pattern that served a request, never its
	// path, which can carry names.
	FieldRoute = "route"
	// FieldStatus is an HTTP status code.
	FieldStatus = "status"
	// FieldBytes is the size of a response body.
	FieldBytes = "bytes"
	// FieldDurationMS is how long something took, in milliseconds.
	FieldDurationMS = "duration_ms"
	// FieldTraceID and FieldSpanID are written by the trace log handler
	// on every line logged inside a span.
	FieldTraceID = "trace_id"
	// FieldSpanID is the span a line was logged in.
	FieldSpanID = "span_id"
	// FieldError is an error's text.
	FieldError = "error"
)
