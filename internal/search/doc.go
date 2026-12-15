// Package search is lore's Meilisearch access layer (ADR-0009): the
// client, the two indexes' settings, and the documents lore writes to
// them. The index is derived from the store and can be rebuilt from it at
// any time; nothing here is the record of anything.
//
// There are two indexes. threads holds one document per pull request or
// issue, and entries one per comment, review or review comment that has a
// body. An entry carries a copy of its thread's fields, so that a filter
// on the thread (is:open label:bug) narrows a search of comments without a
// join, which Meilisearch does not have (IMPL-0002 question 2).
//
// Neither index holds a repository's or an owner's name: a search is
// narrowed by repository id, so a rename needs no reindex, and the
// visibility filter is a list of ids (INV-0002).
//
// The client (client.go) and the filter escaping (filter.go) are copied
// from docz's internal/search, over the same meilisearch-go.
package search
