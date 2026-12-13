// Package github is lore's low-level GitHub client: authentication as the
// App and as a token holder, installation-token minting, rate-limit
// reading, and one classification of GitHub's errors.
//
// It knows nothing about pull requests or reviews. The read and act
// clients are built on it, and the split between them (ADR-0005) is
// theirs to enforce.
//
// Copied from github.com/donaldgifford/boop/internal/platform/github and
// trimmed to what lore uses: the App client, the token client, the
// transports, the rate-limit reader and the error classes. boop's
// discovery, probing and pull request helpers are left behind, and its
// platform package's sentinels live here. The shared module boop ADR-0007
// plans is not published.
package github
