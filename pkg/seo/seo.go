// Package seo is the one call a consumer needs.
//
// It is the façade over the rest of the module: load pages, run the audit
// rules, and return what was found together with what was actually judged. A
// caller that wants a different rule set or a different intake reaches past
// this package into the one that owns that concern; a caller that wants the
// engine's verdict calls [AuditZip] or [AuditDir] and is done.
//
// # What this package does not do
//
// It does not score. The scoring criteria — the weights, the bands, the tier
// split and the reader-facing copy — are the product's own and live in the
// private ffreis-org/ffreis-seo-advisor, split out of this module at commit
// 3dae8ae. What stays here is the measurement, plus the public classification
// in package gate that decides whether a finding fails a build. This package
// must never regrow a score: see AGENTS.md.
//
// # The cross-repo contract
//
// [Result] is now an interface between two repositories rather than two
// packages, so each of its three fields is load-bearing in a way a refactor
// must respect:
//
//   - Findings are the engine's own output: rule-shaped, terse, and written for
//     whoever maintains the rules. The product does not show them to a reader —
//     what it sells is the translation — but a scorer needs every one of them.
//   - Assessed names the checks that had something to judge in this corpus. A
//     scorer cannot derive it: a single-language site produces no hreflang
//     findings and so does a perfect one, and counting the first as a pass
//     awards marks for absent functionality. So applicability is reported here,
//     beside the checks, and a consumer that ignores the field is wrong rather
//     than merely imprecise. This is the invariant AGENTS.md names as guard 3,
//     and it is the reason the field is exported at all.
//   - PagesAudited is the denominator for everything a report says about
//     coverage, and distinguishes "one page, clean" from "two hundred, clean".
//
// Nothing here performs network IO. A URL-based audit needs a fetcher and a
// browser, and the decision to keep both out of this module is what lets the
// audit run in a CI job, a Lambda, a container and a test with identical
// results. The crawl adapter belongs to whoever owns the network; the checks
// that need a browser plug in through [enrich.Enricher].
package seo

import (
	"context"
	"fmt"
	"io"
	"sort"

	"github.com/ffreis-org/ffreis-seo-core/pkg/enrich"
	"github.com/ffreis-org/ffreis-seo-core/pkg/loader"
	"github.com/ffreis-org/ffreis-seo-core/pkg/outputcheck"
	"github.com/ffreis-org/ffreis-seo-core/pkg/seorules"
)

// Request is one audit.
type Request struct {
	// BaseURL is the prefix every audited page's canonical must sit under.
	// Required, and it may carry a path when a deployment serves one language
	// subtree. The origin used to decide whether an hreflang alternate is on
	// this site at all is derived from it; see [seorules.Options].
	BaseURL string
	// Langs names the language subtrees. Empty means infer them.
	Langs []string
	// Limits bounds archive expansion. The zero value means
	// [loader.DefaultLimits].
	Limits loader.Limits
	// Enricher optionally contributes findings from checks this module cannot
	// run — see package enrich. Nil is the default and means the audit is
	// exactly the pure-Go one: no browser, no network, no subprocess.
	//
	// Its findings and its assessed check names are merged into [Result]. Its
	// error is returned, wrapped in [enrich.ErrFailed], rather than being
	// flattened into a clean result.
	Enricher enrich.Enricher
	// Context bounds the [Enricher] call. Nil means [context.Background].
	//
	// It is a field rather than a parameter on every audit function because
	// only the enricher can block: the rest of the audit is pure computation
	// over pages already in memory, so there is nothing for a context to
	// cancel. A caller with no enricher can ignore it entirely.
	Context context.Context
}

// Result is the audited corpus and what was found in it.
//
// It carries no score and no reader-facing prose by design — see the package
// doc's note on the cross-repo contract.
type Result struct {
	// Findings are every finding the engine and any enricher produced.
	Findings []outputcheck.Finding
	// Assessed names the checks that had something to judge, sorted. It is
	// never inferred from Findings and must not be: see the package doc.
	Assessed []string
	// PagesAudited is how many pages were loaded.
	PagesAudited int
}

// AuditDir audits a built site on disk.
func AuditDir(root string, req Request) (Result, error) {
	site, err := loader.FromDir(root, loader.Options{Langs: req.Langs, Limits: req.Limits})
	if err != nil {
		return Result{}, err
	}
	return audit(site, req)
}

// AuditZip audits a built site in a zip archive, without extracting it.
func AuditZip(r io.ReaderAt, size int64, req Request) (Result, error) {
	site, err := loader.FromZip(r, size, loader.Options{Langs: req.Langs, Limits: req.Limits})
	if err != nil {
		return Result{}, err
	}
	return audit(site, req)
}

// AuditTargets audits pages a caller assembled itself — the seam a crawler
// plugs into.
func AuditTargets(targets []outputcheck.Target, req Request) (Result, error) {
	if len(targets) == 0 {
		return Result{}, fmt.Errorf("%w: nothing to audit", loader.ErrNoPages)
	}
	// A caller assembling targets itself has no sitemap to offer, so the
	// sitemap check is left unassessed rather than passed by default.
	return audit(loader.Site{Targets: targets}, req)
}

func audit(site loader.Site, req Request) (Result, error) {
	opts := seorules.Options{BaseURL: req.BaseURL, Sitemap: site.Sitemap, Robots: site.Robots}
	suite, err := seorules.Suite(opts)
	if err != nil {
		return Result{}, err
	}

	targets := site.Targets
	findings := suite.Run(targets)
	assessed := seorules.Assessed(targets, opts)

	if req.Enricher != nil {
		ctx := req.Context
		if ctx == nil {
			ctx = context.Background()
		}
		extraFindings, extraAssessed, err := req.Enricher.Enrich(ctx, targets)
		if err != nil {
			// Returned, not swallowed. An enricher that could not run has not
			// established that the pages are fine, and a result that cannot be
			// told apart from a clean one would be published as one.
			return Result{}, fmt.Errorf("%w: %w", enrich.ErrFailed, err)
		}
		findings = append(findings, extraFindings...)
		assessed = mergeAssessed(assessed, extraAssessed)
	}

	return Result{Findings: findings, Assessed: assessed, PagesAudited: len(targets)}, nil
}

// mergeAssessed unions two assessed lists, deduping and sorting.
//
// An enricher naming a check the engine also assessed is not an error — an
// enricher is free to judge a check the pure rules already cover, and will when
// a browser can see something the tokenizer cannot — but the field is a set, so
// counting it twice would misstate the denominator.
func mergeAssessed(engine, extra []string) []string {
	seen := make(map[string]bool, len(engine)+len(extra))
	out := make([]string, 0, len(engine)+len(extra))
	for _, name := range engine {
		if !seen[name] {
			seen[name] = true
			out = append(out, name)
		}
	}
	for _, name := range extra {
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}
