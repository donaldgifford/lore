// Package k3d holds lore's end-to-end suite against a real cluster: the
// chart installed in k3d with the images built from this tree, a real
// Postgres, a Temporal dev server, and the fake GitHub as a pod
// (test/fakegithub/cmd/fakegithub, seeded by test/k3d/fixture).
//
// Where test/e2e runs the roles in one process and calls their Go, this
// suite is outside the cluster and has what a browser has: the UI's
// origin, through a port-forward. It signs in through the BFF, reads the
// inbox through the BFF's /api proxy and sends a review the same way, so
// what it proves is the deployment: the chart's wiring, the migrate
// hook, each role's mounted secrets, and the path from a webhook to the
// inbox across four pods.
//
// The tests are behind the k3d build tag. `just k3d-e2e` builds the
// images, brings the stack up (test/k3d/up.sh) and runs them; they need
// kubectl on PATH and the cluster's context.
package k3d
