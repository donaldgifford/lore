// Package dispatch hands work to Temporal.
//
// A webhook's transaction cannot also start a workflow, so it leaves a
// row in the store's outbox instead, committed with the events it
// belongs to. The Dispatcher drains the outbox: it claims rows, turns
// each into a Temporal call through a Starter, and marks it done. The
// receiver answers GitHub as soon as the transaction commits; Temporal
// being slow or down delays syncing and loses nothing.
//
// Delivery is at least once and in no promised order, and that is all
// the receivers need: every item is a nudge that names something to go
// and read, never the content itself.
//
// Index rows (with a search block) are the exception: they are not handed
// on one by one. While any wait, the Dispatcher starts the one
// IndexBatch, which claims them itself.
//
// The api role uses a Starter too, for one thing: Starter.Acted, after
// a person's review or comment reached GitHub. It cannot write the log
// (ADR-0005), so it hints the thread, and the worker reads it without
// waiting for a burst to settle and records what it finds as an action
// event.
package dispatch
