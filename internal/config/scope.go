package config

import (
	"path"
	"slices"
)

// Repo is what scope matching needs to know about a repository.
type Repo struct {
	Owner    string
	Name     string
	Archived bool
	Fork     bool
}

// Scope returns the scope block for owner.
func (c *Config) Scope(owner string) (*Scope, bool) {
	owner = lower(owner)
	i := slices.IndexFunc(c.Scopes, func(s *Scope) bool { return s.Owner == owner })
	if i < 0 {
		return nil, false
	}
	return c.Scopes[i], true
}

// InScope reports whether lore ingests repo: its owner has a scope block
// and the repository passes that block's filters. An installation with no
// scope block is not ingested at all.
func (c *Config) InScope(repo Repo) bool {
	scope, ok := c.Scope(repo.Owner)
	return ok && scope.Admits(repo)
}

// Admits reports whether repo passes the block's filters: it matches an
// include and no exclude, and is not an archived repository or a fork
// unless those are admitted. Names are matched lowercased.
func (s *Scope) Admits(repo Repo) bool {
	if repo.Archived && !s.Archived {
		return false
	}
	if repo.Fork && !s.Forks {
		return false
	}
	name := lower(repo.Name)
	return matchAny(s.Include, name) && !matchAny(s.Exclude, name)
}

func matchAny(patterns []string, name string) bool {
	return slices.ContainsFunc(patterns, func(pattern string) bool {
		// Patterns were validated at load, so the error cannot occur.
		ok, err := path.Match(lower(pattern), name)
		return err == nil && ok
	})
}
