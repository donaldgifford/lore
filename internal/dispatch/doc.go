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
package dispatch
