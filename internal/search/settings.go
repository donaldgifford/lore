package search

import "github.com/meilisearch/meilisearch-go"

// Version is the version of the two indexes' settings and of the
// documents written to them, as one number. Change any of them, a field,
// a setting or how a document is built, and raise it: Phase 8 rebuilds
// an index whose version is older than this one, since a document
// written by an older build may lack what a newer search filters on.
const Version = 2

// The two indexes.
const (
	ThreadsIndex = "threads"
	EntriesIndex = "entries"
)

// primaryKey names every document's id.
const primaryKey = "id"

// Attribute names that both indexes' settings use: the JSON names of the
// documents' fields.
const (
	attrRepoID         = "repo_id"
	attrTitle          = "title"
	attrNumber         = "number"
	attrKind           = "kind"
	attrState          = "state"
	attrAuthor         = "author"
	attrLabels         = "labels"
	attrAssignees      = "assignees"
	attrPaths          = "paths"
	attrDirs           = "dirs"
	attrBody           = "body"
	attrReviewDecision = "review_decision"
	attrChecks         = "checks"
	attrCreatedAt      = "created_at"
)

// maxValuesPerFacet is how many values of one facet Meilisearch counts.
// Its default of 100 is fewer than the repositories one person can see in
// the homelab, and a facet of repo_id that stops at 100 would hide the
// rest from the counts.
const maxValuesPerFacet = 1000

// rankingRules put sort first, as docz-api's DESIGN-0005 does: a sort
// that is asked for is then a total order over the hits, and not a
// tie-break inside relevance. A search with no sort ranks as it would
// with the default rules.
var rankingRules = []string{"sort", "words", "typo", "proximity", "attribute", "exactness"}

// typoTolerance is Meilisearch's default with typos off on paths and
// dirs (INV-0002): values.yml is not values.yaml. The tokenizer is the
// default, which INV-0002 found ranks the right document first.
var typoTolerance = &meilisearch.TypoTolerance{
	Enabled:             true,
	MinWordSizeForTypos: meilisearch.MinWordSizeForTypos{OneTypo: 5, TwoTypos: 9},
	DisableOnWords:      []string{},
	DisableOnAttributes: []string{attrPaths, attrDirs},
}

// Indexes are the two indexes and their settings, as Ensure takes them.
func Indexes() []Index { return Pair{Threads: ThreadsIndex, Entries: EntriesIndex}.Indexes() }

// Pair names one threads index and one entries index, built together. A
// rebuild makes a new pair beside the live one (IMPL-0002 question 6).
type Pair struct {
	Threads string `json:"threads"`
	Entries string `json:"entries"`
}

// PairNamed is the pair whose names end in suffix: threads_<suffix> and
// entries_<suffix>. Index names allow letters, digits, - and _.
func PairNamed(suffix string) Pair {
	return Pair{Threads: ThreadsIndex + "_" + suffix, Entries: EntriesIndex + "_" + suffix}
}

// IsZero reports whether p names no indexes.
func (p Pair) IsZero() bool { return p == Pair{} }

// Indexes are p's two indexes with their settings.
func (p Pair) Indexes() []Index {
	return []Index{
		{UID: p.Threads, Settings: threadsSettings()},
		{UID: p.Entries, Settings: entriesSettings()},
	}
}

func threadsSettings() *meilisearch.Settings {
	return &meilisearch.Settings{
		// In this order: the order is the attribute ranking rule's.
		SearchableAttributes: []string{attrTitle, attrLabels, attrPaths, attrBody},
		FilterableAttributes: []string{
			attrRepoID, attrNumber, attrKind, attrState, "is_draft", attrAuthor, "author_is_bot", attrLabels,
			attrAssignees, attrReviewDecision, attrChecks, attrPaths, attrDirs, "jira_keys",
			attrCreatedAt, "updated_at", "closed_at",
		},
		// id last: the tie-break that makes a requested sort a total
		// order across pages.
		SortableAttributes: []string{attrCreatedAt, "updated_at", "closed_at", primaryKey},
		RankingRules:       rankingRules,
		TypoTolerance:      typoTolerance,
		Faceting:           &meilisearch.Faceting{MaxValuesPerFacet: maxValuesPerFacet},
	}
}

func entriesSettings() *meilisearch.Settings {
	return &meilisearch.Settings{
		SearchableAttributes: []string{attrBody},
		FilterableAttributes: []string{
			attrRepoID, attrNumber, "entry_kind", "commenter", attrCreatedAt,
			attrKind, attrState, "is_draft", attrLabels, attrAuthor, "author_is_bot", attrAssignees, attrPaths, attrDirs,
			attrReviewDecision, attrChecks,
		},
		SortableAttributes: []string{attrCreatedAt, primaryKey},
		RankingRules:       rankingRules,
		TypoTolerance:      typoTolerance,
		Faceting:           &meilisearch.Faceting{MaxValuesPerFacet: maxValuesPerFacet},
	}
}
