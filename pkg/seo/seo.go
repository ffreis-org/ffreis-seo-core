// Package seo is the one call a consumer needs.
//
// It is the façade over the rest of the module: load pages, run the audit
// rules, score them against the declared criteria, and return a report whose
// free and paid surfaces are separate types. A caller that wants a different
// rule set, different criteria or a different intake reaches past this package
// into the one that owns that concern; a caller that wants the product's
// behaviour calls [AuditZip] or [AuditDir] and is done.
//
// Nothing here performs network IO. A URL-based audit needs a fetcher and a
// browser, and the decision to keep both out of this module is what lets the
// audit run in a CI job, a Lambda, a container and a test with identical
// results. The crawl adapter belongs to whoever owns the network.
package seo

import (
	"fmt"
	"io"

	"github.com/ffreis-org/ffreis-seo-core/pkg/advisor"
	"github.com/ffreis-org/ffreis-seo-core/pkg/loader"
	"github.com/ffreis-org/ffreis-seo-core/pkg/outputcheck"
	"github.com/ffreis-org/ffreis-seo-core/pkg/seorules"
)

// Request is one audit.
type Request struct {
	// BaseURL is the site's production origin. Required: see
	// [seorules.Options].
	BaseURL string
	// Langs names the language subtrees. Empty means infer them.
	Langs []string
	// Limits bounds archive expansion. The zero value means
	// [loader.DefaultLimits].
	Limits loader.Limits
	// Criteria overrides the shipped criteria registry. The zero value means
	// [advisor.Default].
	Criteria *advisor.Registry
}

// Result is the audited corpus and what was concluded about it.
type Result struct {
	// Report carries the score and every recommendation, including paid-tier
	// content. Call [advisor.Report.Free] for the pre-payment surface.
	Report advisor.Report
	// Findings are the raw engine findings, kept so a caller that wants to
	// render its own view is not forced to re-run the audit.
	//
	// These are the tool's own output: rule-shaped, terse, and written for
	// whoever maintains the rules. The product deliberately does not show
	// them — what it sells is the translation in Report, and leaking the raw
	// list would give away the part a report is paid for while being less
	// useful to the reader than the thing it replaced.
	Findings []outputcheck.Finding
	// PagesAudited is how many pages were loaded.
	PagesAudited int
}

// AuditDir audits a built site on disk.
func AuditDir(root string, req Request) (Result, error) {
	targets, err := loader.FromDir(root, loader.Options{Langs: req.Langs, Limits: req.Limits})
	if err != nil {
		return Result{}, err
	}
	return audit(targets, req)
}

// AuditZip audits a built site in a zip archive, without extracting it.
func AuditZip(r io.ReaderAt, size int64, req Request) (Result, error) {
	targets, err := loader.FromZip(r, size, loader.Options{Langs: req.Langs, Limits: req.Limits})
	if err != nil {
		return Result{}, err
	}
	return audit(targets, req)
}

// AuditTargets audits pages a caller assembled itself — the seam a crawler
// plugs into.
func AuditTargets(targets []outputcheck.Target, req Request) (Result, error) {
	if len(targets) == 0 {
		return Result{}, fmt.Errorf("%w: nothing to audit", loader.ErrNoPages)
	}
	return audit(targets, req)
}

func audit(targets []outputcheck.Target, req Request) (Result, error) {
	suite, err := seorules.Suite(seorules.Options{BaseURL: req.BaseURL})
	if err != nil {
		return Result{}, err
	}
	registry := advisor.Default()
	if req.Criteria != nil {
		registry = *req.Criteria
	}

	findings := suite.Run(targets)
	report, err := advisor.Score(registry, advisor.Input{
		Findings:     findings,
		Assessed:     seorules.Assessed(targets),
		PagesAudited: len(targets),
	})
	if err != nil {
		return Result{}, err
	}
	return Result{Report: report, Findings: findings, PagesAudited: len(targets)}, nil
}
