// Package service is what lore does for a principal, apart from any way
// of asking for it. The HTTP API calls it today; anything else that
// answers the same questions (DESIGN-0003's agents) calls the same
// functions, so the rules are written once.
//
// Every function takes the auth.Principal it acts for and reads only
// through that principal's AllowedRepos (ADR-0004). Nothing here knows
// about HTTP: results are plain types, and failures are errors a
// transport maps.
package service
