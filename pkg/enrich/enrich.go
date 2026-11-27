// Package enrich declares the seam for checks this module deliberately cannot
// run.
//
// # Why the port is here and the tool is not
//
// The audit this module performs is pure: pages in, findings out, no network
// and no browser. That is what lets the same audit run in a CI job, a Lambda, a
// container and a unit test and reach the same verdict, and it is the property
// most worth keeping. But some of what a reader wants judged — rendering
// performance, accessibility against a real layout, HTML validity by the W3C's
// own parser — cannot be answered without exactly the things this module
// refuses to own. Lighthouse, axe and vnu live in the product's container
// worker.
//
// So the seam is declared here rather than invented there. A port the core
// names is one port with one shape; a port the worker invents is a private
// arrangement between two repositories that nothing checks, and the first
// consequence of that is findings the gate has never heard of.
//
// # What an enricher owes the rest of the module
//
// Two things, both of which exist because of mistakes this module has already
// made once:
//
//   - **Findings named by check.** [outputcheck.Finding.Check] must carry a
//     check name, and that name is classified by package gate like any other.
//     An enricher reporting a name no policy classifies fails the gate as drift
//     — see gate's ValidateAgainstChecks. The enricher is not exempt from the
//     invariant just because its check runs elsewhere.
//   - **Applicability, reported.** The second return value names the checks the
//     enricher actually had something to judge. It is the same contract
//     seorules.Assessed holds for the pure checks and it exists for the same
//     reason: "ran and found nothing" and "never ran" look identical in a
//     finding list, and a scorer that cannot tell them apart awards marks for
//     absent functionality.
//
// An enricher that fails must return an error. Returning no findings instead is
// the failure mode worth naming explicitly, because it is the convenient one: a
// browser that would not start then reads as a page with nothing wrong with it.
// Callers wrap the error in [ErrFailed] so an enricher failure stays
// distinguishable from a clean run and from an intake error.
//
// This package contains no tool invocation, no exec, no HTTP client and no
// dependency that could acquire one. It is an interface, an adapter for
// functions, and a sentinel error.
package enrich

import (
	"context"
	"errors"

	"github.com/ffreis-org/ffreis-seo-core/pkg/outputcheck"
)

// ErrFailed marks an error as coming from an enricher rather than from the
// audit or the intake.
//
// It matters to an operator and to a scorer: a report missing its performance
// findings because the browser crashed is a different artefact from one missing
// them because the site is fast, and only one of the two should be published.
var ErrFailed = errors.New("enricher failed")

// Enricher contributes findings from checks that need a browser, a network or
// an external tool.
//
// Implementations live outside this module. The context is honoured: an
// enricher is the only part of an audit that can block, so it is the only part
// that needs cancelling.
type Enricher interface {
	// Enrich judges targets and returns its findings and the names of the
	// checks it assessed. A nil error with no findings means every check it
	// assessed passed — so an implementation that could not run must return an
	// error rather than an empty slice.
	Enrich(ctx context.Context, targets []outputcheck.Target) (findings []outputcheck.Finding, assessed []string, err error)
}

// Func adapts a plain function into an [Enricher], so a one-off or a test
// double does not need its own type.
type Func func(ctx context.Context, targets []outputcheck.Target) ([]outputcheck.Finding, []string, error)

// Enrich implements [Enricher].
func (f Func) Enrich(ctx context.Context, targets []outputcheck.Target) ([]outputcheck.Finding, []string, error) {
	return f(ctx, targets)
}
