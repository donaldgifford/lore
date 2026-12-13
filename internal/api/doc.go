// Package api is lore's HTTP API: the handlers behind api/openapi.yaml
// (ADR-0001).
//
// The server interface and the models are generated into the gen package
// by oapi-codegen. Handlers here are thin: each resolves its arguments and
// calls a function in the service layer, so that a second transport can
// call the same functions and cannot drift on access or behaviour. Errors
// leave as RFC 9457 problems with a stable code.
package api
