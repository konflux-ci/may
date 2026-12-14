// Package unitutils provides shared test doubles for MAY unit tests.
//
// The package is intentionally untagged so every module in the workspace
// (may and the drivers) can import it. Its only MAY production dependency is
// the API package (github.com/konflux-ci/may/api/v1alpha1), which the fake
// client registers in its scheme. Internal tests in the API package itself
// cannot import unitutils, because that import would create a cycle.
//
// It must not import higher-level MAY packages (pkg/*, internal/*) or driver
// packages: doing so would create import cycles for internal tests and across
// modules.
package unitutils
