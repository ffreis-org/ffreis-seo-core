package seorules

import (
	"fmt"
	"strings"

	"github.com/ffreis-org/ffreis-seo-core/pkg/outputcheck"
)

// robotsAllows reports a robots.txt that blocks the site it is meant to serve.
//
// This is the same severity as page_is_indexable and the same shape of defect:
// a site that has told crawlers to go away is not ranked badly, it is absent.
// `Disallow: /` under `User-agent: *` is one line, it is easy to leave behind
// after a staging deploy, and nothing else in an audit notices it.
//
// Both findings require a sitemap that offers pages, which is what makes them
// contradictions rather than opinions:
//
//   - The root is disallowed for a crawler that matters, while sitemap.xml
//     asks for pages to be indexed. Nothing on the site can be reached, so no
//     other finding in the report means anything.
//   - A specific page sitemap.xml offers is disallowed. The sitemap asks a
//     crawler to fetch it and robots.txt refuses.
//
// Without a sitemap offering anything, `Disallow: /` is a coherent statement
// that a site is not for indexing, and it is silent here. That is not a
// hypothetical: casaboa.ffreis.com is a dev-only deployment whose robots.txt
// says exactly that, in a comment, and a blocking finding would fail its build
// on a decision its owner made on purpose. A disallowed path the sitemap does
// not offer is the same story at page scale — /admin/, /cart/, an internal
// search — and is also silent.
//
// A production site that is closed to crawling and ships no sitemap is
// therefore not reported here. That is deliberate: this package decides
// builds, and "is this site meant to be indexed at all" is not a question the
// artifact answers. Submitting a site for a paid audit does imply the intent,
// which makes it the advisor's to raise, not the gate's.
type robotsAllows struct {
	origin  string
	robots  []byte
	sitemap []byte
}

func (robotsAllows) Name() string { return CheckRobotsAllows }

func (r robotsAllows) CheckAll(targets []outputcheck.Target) []outputcheck.Finding {
	if len(r.robots) == 0 {
		return nil // no robots.txt shipped; unassessed, not a defect
	}
	groups, _ := parseRobots(r.robots)
	if len(groups) == 0 {
		return nil
	}
	// No sitemap offering pages means nothing contradicts robots.txt, and a
	// closed site is then a coherent choice rather than a defect.
	offered := sitemapRouteSet(r.sitemap, r.origin)
	if len(offered) == 0 {
		return nil
	}

	finding := func(route, lang, msg string) outputcheck.Finding {
		return outputcheck.Finding{
			Rule:    "audit: robots.txt lets crawlers reach the site",
			Route:   route,
			Lang:    lang,
			Check:   CheckRobotsAllows,
			Message: msg,
		}
	}

	// The root first. If it is blocked, every other finding about this site is
	// noise beside it, so it is reported alone.
	for _, g := range groups {
		if !g.appliesToASearchCrawler() || !g.blocks("/") {
			continue
		}
		return []outputcheck.Finding{finding("/"+RobotsFileName, "", fmt.Sprintf(
			"robots.txt disallows / for %s, yet sitemap.xml offers %d page(s) for indexing — every page on this site is closed to crawling, so nothing else in this report can take effect until that line changes",
			g.describeAgents(), len(offered)))}
	}

	var findings []outputcheck.Finding
	for _, t := range targets {
		route := pagePath(t)
		if !offered[route] {
			continue // not offered for indexing, so a block on it is a choice
		}
		for _, g := range groups {
			if !g.appliesToASearchCrawler() || !g.blocks(urlPathOf(route)) {
				continue
			}
			findings = append(findings, finding(t.Route, t.Lang, fmt.Sprintf(
				"sitemap.xml offers %s but robots.txt disallows it for %s — the sitemap asks a crawler to fetch the page and robots.txt refuses, so the entry is wasted and the page is not indexed",
				urlPathOf(route), g.describeAgents())))
			break
		}
	}
	return findings
}

// RobotsFileName mirrors loader.RobotsName; see sitemapFileName for why it is
// duplicated rather than imported.
const RobotsFileName = "robots.txt"

// urlPathOf turns a normalised corpus route back into the path a robots.txt
// rule is written against.
func urlPathOf(route string) string {
	if route == "" {
		return "/"
	}
	return "/" + route
}

// sitemapRouteSet is the set of routes sitemap.xml asks to have indexed.
func sitemapRouteSet(doc []byte, origin string) map[string]bool {
	if len(doc) == 0 {
		return nil
	}
	locs, _, err := sitemapLocs(doc)
	if err != nil {
		return nil // sitemap_valid's finding, not ours
	}
	out := map[string]bool{}
	for _, loc := range locs {
		if sameSite(loc, origin) {
			out[normalizeRoute(strings.TrimPrefix(loc, origin))] = true
		}
	}
	return out
}

// ──────────────────────────────────────────────────────── robots.txt parsing ──

type robotsRule struct {
	allow bool
	path  string
}

type robotsGroup struct {
	agents []string
	rules  []robotsRule
}

// parseRobots reads the subset of robots.txt this check needs: the
// User-agent groups with their Allow/Disallow rules, and the Sitemap
// directives, which are global rather than per-group.
//
// Deliberately not a full implementation. The `*` and `$` pattern syntax is
// treated as a literal prefix rather than expanded, which can only make a
// rule match FEWER paths than it really does — so this under-reports rather
// than over-reports, which is the right direction for something that fails
// builds. Every robots.txt in the fleet today is three lines of User-agent,
// Allow and Sitemap.
func parseRobots(b []byte) (groups []robotsGroup, sitemaps []string) {
	var cur *robotsGroup
	// Consecutive User-agent lines share one group's rules, per the spec.
	startingGroup := false

	for _, raw := range strings.Split(string(b), "\n") {
		line := raw
		if i := strings.IndexByte(line, '#'); i >= 0 {
			line = line[:i]
		}
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		field, value, found := strings.Cut(line, ":")
		if !found {
			continue
		}
		field = strings.ToLower(strings.TrimSpace(field))
		value = strings.TrimSpace(value)

		switch field {
		case "user-agent":
			if cur == nil || !startingGroup {
				groups = append(groups, robotsGroup{})
				cur = &groups[len(groups)-1]
				startingGroup = true
			}
			cur.agents = append(cur.agents, strings.ToLower(value))
		case "allow", "disallow":
			if cur == nil {
				continue // a rule before any User-agent belongs to nobody
			}
			startingGroup = false
			// An empty value is not a path rule. For Disallow it means
			// "nothing is disallowed"; for Allow it means nothing at all.
			// Keeping either as a rule with an empty path would be worse than
			// dropping it, because "" is a prefix of every path — one stray
			// `Allow:` line would mark the whole site crawlable.
			if value == "" {
				continue
			}
			cur.rules = append(cur.rules, robotsRule{allow: field == "allow", path: value})
		case "sitemap":
			sitemaps = append(sitemaps, value)
		}
	}
	return groups, sitemaps
}

// appliesToASearchCrawler reports whether this group governs a crawler whose
// absence would matter. A group aimed at one scraper is not an SEO defect.
func (g robotsGroup) appliesToASearchCrawler() bool {
	for _, a := range g.agents {
		switch a {
		case "*", "googlebot", "bingbot":
			return true
		}
	}
	return false
}

func (g robotsGroup) describeAgents() string {
	if len(g.agents) == 0 {
		return "an unnamed user-agent"
	}
	quoted := make([]string, 0, len(g.agents))
	for _, a := range g.agents {
		quoted = append(quoted, fmt.Sprintf("%q", a))
	}
	return "User-agent " + strings.Join(quoted, ", ")
}

// blocks reports whether this group forbids path.
//
// Longest matching rule wins, and Allow wins a tie — which is what makes the
// common `Disallow: /` plus `Allow: /` pair mean "allowed" rather than
// "blocked". Getting that backwards would report every site that writes it.
//
// Both slash forms of the path are considered, because the two sides spell the
// same URL differently and neither can be made to yield. A rule is written
// against the served URL, which for this fleet's clean-URL builds is
// "/about/"; a route arrives here through normalizeRoute, which collapses
// "/about/" and "/about" to one identity on purpose and cannot say which the
// page had. Testing only the bare form missed `Disallow: /secret/` entirely;
// testing only the slashed form would miss `Disallow: /secret`. Taking the
// longest match across both gets every case right, including a nested Allow
// re-opening part of a disallowed tree.
func (g robotsGroup) blocks(path string) bool {
	variants := []string{path}
	if !strings.HasSuffix(path, "/") {
		variants = append(variants, path+"/")
	}

	longestAllow, longestDisallow := -1, -1
	for _, r := range g.rules {
		matched := false
		for _, v := range variants {
			if strings.HasPrefix(v, r.path) {
				matched = true
				break
			}
		}
		if !matched {
			continue
		}
		if r.allow {
			longestAllow = max(longestAllow, len(r.path))
			continue
		}
		longestDisallow = max(longestDisallow, len(r.path))
	}
	return longestDisallow > longestAllow
}
