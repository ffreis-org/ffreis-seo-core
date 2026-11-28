package seorules

import (
	"fmt"
	"strings"

	"github.com/ffreis-org/ffreis-seo-core/pkg/htmlscan"
	"github.com/ffreis-org/ffreis-seo-core/pkg/outputcheck"
)

// ──────────────────────────────────────────────────────────── indexability ──

// indexable reports pages that forbid indexing in a build that asks for it.
//
// `meta_complete` requires a <meta name="robots"> tag but never reads it, so a
// page shipping `content="noindex,nofollow"` satisfied that requirement and
// the audit came back clean. That is the most consequential thing this engine
// can get wrong: a noindex page is not ranked badly, it is absent, and an
// audit that calls it healthy is worse than no audit.
//
// Not every noindex is a defect, which is why this is not simply "report every
// noindex". A 404, a thank-you page or an internal search result is correctly
// excluded, and reporting those is how a gate earns the reputation that gets
// it deleted. Two cases are unambiguous and only those are reported:
//
//   - The page is listed in sitemap.xml. A sitemap is a request to index, so
//     the site is simultaneously asking for the page and refusing it. Whatever
//     the owner intended, it is not both of these.
//   - The page is the site root. A site being audited for search performance
//     whose front door refuses indexing is a defect however the rest is
//     arranged, and it is the case that costs the most.
//
// Anything else is a deliberate exclusion and stays silent.
type indexable struct {
	origin  string
	sitemap []byte
}

func (indexable) Name() string { return CheckIndexable }

func (ix indexable) CheckAll(targets []outputcheck.Target) []outputcheck.Finding {
	listed := ix.sitemapRoutes()

	var findings []outputcheck.Finding
	for _, t := range targets {
		directives := blockingRobotsDirectives(htmlscan.Tokenize(t.HTML))
		if len(directives) == 0 {
			continue
		}
		route := pagePath(t)
		finding := func(msg string) outputcheck.Finding {
			return outputcheck.Finding{
				Rule:    "audit: every page offered for indexing allows it",
				Route:   t.Route,
				Lang:    t.Lang,
				Check:   CheckIndexable,
				Message: msg,
			}
		}
		switch {
		case listed[route]:
			findings = append(findings, finding(fmt.Sprintf(
				"this page declares %s yet sitemap.xml lists it — the sitemap asks search engines to index the page and the page refuses, so it is dropped and the sitemap entry is wasted", strings.Join(directives, " and "))))
		case route == "":
			findings = append(findings, finding(fmt.Sprintf(
				"the site's front page declares %s — it is excluded from search results entirely, which no amount of other work on this site can compensate for", strings.Join(directives, " and "))))
		}
	}
	return findings
}

// sitemapRoutes is the set of routes sitemap.xml asks to have indexed. Nil
// when there is no sitemap, in which case only the site-root case can be
// judged.
func (ix indexable) sitemapRoutes() map[string]bool {
	if len(ix.sitemap) == 0 {
		return nil
	}
	locs, _, err := sitemapLocs(ix.sitemap)
	if err != nil {
		return nil // a sitemap that does not parse is sitemap_valid's finding, not ours
	}
	routes := map[string]bool{}
	for _, loc := range locs {
		if sameSite(loc, ix.origin) {
			routes[normalizeRoute(strings.TrimPrefix(loc, ix.origin))] = true
		}
	}
	return routes
}

// blockingRobotsDirectives names every tag on the page that forbids indexing,
// in document order, so the finding can quote what it found rather than
// assert that something somewhere said no.
//
// Both the generic `robots` name and crawler-specific ones are read: a
// `googlebot` noindex excludes the page from the only index most sites care
// about, and a reader who had to be told "robots is fine but googlebot is not"
// would rightly ask why we looked at one and not the other.
//
// Takes the token stream rather than the HTML so the page is parsed once for
// all three names, not once per name.
func blockingRobotsDirectives(tags []htmlscan.Tag) []string {
	var out []string
	for _, name := range []string{"robots", "googlebot", "bingbot"} {
		content := htmlscan.MetaContent(tags, "name", name)
		if content == "" {
			continue
		}
		for _, token := range strings.Split(strings.ToLower(content), ",") {
			switch strings.TrimSpace(token) {
			// `none` is defined as noindex plus nofollow, and is easy to
			// reach for without realising it carries noindex.
			case "noindex", "none":
				out = append(out, fmt.Sprintf("<meta name=%q content=%q>", name, content))
			}
		}
	}
	return out
}

// ─────────────────────────────────────────────────────── canonical identity ──

// canonicalSelf reports a page whose canonical URL names a different page.
//
// `canonical_belongs_to_site` only asks whether the canonical is under the
// base URL, so a page canonicalising to the homepage — or to any other page on
// the same site — passed. That is self-deindexing: the page tells search
// engines to index something else instead of it, and they do.
//
// The partial-build discrimination from hreflang applies here for the same
// reason. The fleet builds a multi-language site one language at a time, so a
// dist holds pages at its root whose canonicals correctly name the deployed
// /en/ URL that is not in this artifact. Those are right, and reporting them
// would fire on every page of several live sites.
type canonicalSelf struct{ origin string }

func (canonicalSelf) Name() string { return CheckCanonicalSelf }

func (c canonicalSelf) CheckAll(targets []outputcheck.Target) []outputcheck.Finding {
	byRoute := map[string]outputcheck.Target{}
	for _, t := range targets {
		byRoute[pagePath(t)] = t
	}

	var findings []outputcheck.Finding
	for _, t := range targets {
		href := parse(t.HTML).canonical
		// Absent, relative and off-site canonicals are all
		// canonical_belongs_to_site's findings. Reporting them again here
		// would double-count one defect.
		if href == "" || !isAbsoluteHTTP(href) || !sameSite(href, c.origin) {
			continue
		}
		claimed := normalizeRoute(strings.TrimPrefix(href, c.origin))
		self := pagePath(t)
		if claimed == self {
			continue
		}
		if outsideThisInput(claimed, self, byRoute) {
			continue // the deployed URL for this same page, in a subtree this input omits
		}
		finding := func(msg string) outputcheck.Finding {
			return outputcheck.Finding{
				Rule:    "audit: every page claims itself as the canonical URL",
				Route:   t.Route,
				Lang:    t.Lang,
				Check:   CheckCanonicalSelf,
				Message: msg,
			}
		}
		if other, audited := byRoute[claimed]; audited {
			findings = append(findings, finding(fmt.Sprintf(
				"canonical %q names %s, a different page in this build — this page is asking search engines to index that one instead of itself, so it drops out of results", href, routeLabel(other))))
			continue
		}
		findings = append(findings, finding(fmt.Sprintf(
			"canonical %q is on this site but names no page in this build — a canonical pointing at a URL that does not exist leaves the page with no indexable identity at all", href)))
	}
	return findings
}

// routeLabel describes a target the way a reader navigates to it.
func routeLabel(t outputcheck.Target) string {
	if t.Lang == "" {
		return t.Route
	}
	return "/" + t.Lang + t.Route
}
