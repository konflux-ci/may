// Package unitutils provides shared test doubles for MAY unit tests.
//
// The package is intentionally untagged so every module in the workspace
// (may and the drivers) can import it. It must not import MAY production
// packages or driver packages: doing so would create import cycles for
// internal tests and across modules.
package unitutils
