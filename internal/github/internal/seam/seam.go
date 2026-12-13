// Package seam holds the key to what the GitHub clients keep from the
// rest of the module.
//
// A person's token can write to GitHub, and only package act may use it
// to (ADR-0005). user.Client gives up the client under it for a Key, and
// a Key can be named only by a package under internal/github, since this
// package is internal to that tree.
package seam

// Key opens user.Client.Raw. Its value says nothing: being able to name
// the type is the permission.
type Key struct{}
