// Package act writes to GitHub as one person, with that person's own
// token (ADR-0005).
//
// It is the only package that writes to GitHub, and the only way to a
// Client is As, which takes someone who signed in and the tokens they
// were issued. There is no constructor from a token, so a Client cannot
// be built on an installation token, and nothing converts between a
// Client and read.Client, which reads as an installation and has no
// method that writes. A test holds the package to that shape.
//
// A review or a comment made here is the person's on GitHub: GitHub
// decides whether they may make it, and refuses them as it would on its
// own pages. Callers record what they are about to do before they call
// As, and what came of it after.
package act
