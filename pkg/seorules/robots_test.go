package seorules

import (
	"testing"

	"github.com/ffreis-org/ffreis-seo-core/pkg/outputcheck"
)

func offeringSitemap(routes ...string) []byte {
	doc := `<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">`
	for _, r := range routes {
		doc += "<url><loc>" + base + r + "</loc></url>"
	}
	return []byte(doc + `</urlset>`)
}

func robotsFindings(t *testing.T, robots, sitemap []byte, targets ...outputcheck.Target) []string {
	t.Helper()
	var out []string
	for _, f := range (robotsAllows{origin: base, robots: robots, sitemap: sitemap}).CheckAll(targets) {
		if f.Check != CheckRobotsAllows {
			t.Errorf("finding carries check %q", f.Check)
		}
		out = append(out, f.Message)
	}
	return out
}

const openRobots = "User-agent: *\nAllow: /\nSitemap: https://example.com/sitemap.xml\n"

// The shape every site in the fleet actually ships.
func TestRobotsAcceptsTheFleetsOwnRobotsTxt(t *testing.T) {
	got := robotsFindings(t, []byte(openRobots), offeringSitemap("/", "/pricing/"),
		outputcheck.Target{Route: "/", Lang: ""},
		outputcheck.Target{Route: "/pricing/", Lang: ""})
	if len(got) != 0 {
		t.Errorf("an open robots.txt reported %v", got)
	}
}

// A site closed to crawling while its sitemap asks for pages cannot have
// meant both.
func TestRobotsReportsAClosedSiteThatAlsoShipsASitemap(t *testing.T) {
	got := robotsFindings(t, []byte("User-agent: *\nDisallow: /\n"), offeringSitemap("/", "/pricing/"),
		outputcheck.Target{Route: "/", Lang: ""})
	if !hasSubstr(got, "disallows / for") {
		t.Fatalf("a wholly closed site went unreported: %v", got)
	}
	if !hasSubstr(got, "offers 2 page(s)") {
		t.Errorf("the finding does not name the contradiction: %v", got)
	}
}

// The case that decides whether this check is usable. casaboa.ffreis.com is a
// dev-only deployment whose robots.txt says `Disallow: /` with a comment
// explaining why, and ships no sitemap. Blocking its build would be failing a
// decision its owner made on purpose.
func TestRobotsStaysSilentOnACoherentlyClosedSite(t *testing.T) {
	closed := []byte("# dev-only, not for indexing\nUser-agent: *\nDisallow: /\n")
	for _, sitemap := range [][]byte{nil, []byte(`<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9"></urlset>`)} {
		got := robotsFindings(t, closed, sitemap, outputcheck.Target{Route: "/", Lang: ""})
		if len(got) != 0 {
			t.Errorf("a closed site with no sitemap offering anything reported %v", got)
		}
	}
}

// `Disallow: /` with `Allow: /` is the common pair and means allowed: equal
// length, and Allow wins a tie. Getting this backwards would report every
// site that writes it.
func TestRobotsHonoursAllowWinningATie(t *testing.T) {
	got := robotsFindings(t, []byte("User-agent: *\nDisallow: /\nAllow: /\n"), offeringSitemap("/"),
		outputcheck.Target{Route: "/", Lang: ""})
	if len(got) != 0 {
		t.Errorf("Disallow:/ with Allow:/ reported %v; Allow wins an equal-length tie", got)
	}
}

func TestRobotsPerPageContradictions(t *testing.T) {
	cases := []struct {
		name     string
		robots   string
		offered  []string
		route    string
		wantFind bool
	}{
		{
			name:     "a disallowed path the sitemap offers",
			robots:   "User-agent: *\nDisallow: /secret/\n",
			offered:  []string{"/", "/secret/"},
			route:    "/secret/",
			wantFind: true,
		},
		{
			name:    "a disallowed path the sitemap does not offer is a choice",
			robots:  "User-agent: *\nDisallow: /admin/\n",
			offered: []string{"/"},
			route:   "/admin/",
		},
		{
			name:    "longest match wins, so a nested Allow re-opens a path",
			robots:  "User-agent: *\nDisallow: /docs/\nAllow: /docs/public/\n",
			offered: []string{"/", "/docs/public/"},
			route:   "/docs/public/",
		},
		{
			name:     "and the rest of the disallowed tree stays closed",
			robots:   "User-agent: *\nDisallow: /docs/\nAllow: /docs/public/\n",
			offered:  []string{"/", "/docs/private/"},
			route:    "/docs/private/",
			wantFind: true,
		},
		{
			name:    "a group aimed at one scraper is not an SEO defect",
			robots:  "User-agent: SomeScraper\nDisallow: /\n",
			offered: []string{"/", "/pricing/"},
			route:   "/pricing/",
		},
		{
			name:     "googlebot alone is enough",
			robots:   "User-agent: Googlebot\nDisallow: /pricing/\n",
			offered:  []string{"/", "/pricing/"},
			route:    "/pricing/",
			wantFind: true,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := robotsFindings(t, []byte(c.robots), offeringSitemap(c.offered...),
				outputcheck.Target{Route: c.route, Lang: ""})
			if (len(got) > 0) != c.wantFind {
				t.Errorf("reported=%v want=%v (%v)", len(got) > 0, c.wantFind, got)
			}
		})
	}
}

// A noindex page and a robots-blocked page are different defects and must not
// be reported as one. Here robots.txt is open and the page is noindex, so only
// page_is_indexable has anything to say.
func TestRobotsDoesNotDuplicateTheIndexabilityFinding(t *testing.T) {
	if got := robotsFindings(t, []byte(openRobots), offeringSitemap("/"),
		outputcheck.Target{Route: "/", Lang: "", HTML: robotsHead("https://example.com/", "robots", "noindex")}); len(got) != 0 {
		t.Errorf("robots_allows_crawling reported a noindex page: %v", got)
	}
}

func TestParseRobots(t *testing.T) {
	doc := []byte(`# a comment
User-agent: *
User-agent: Googlebot
Disallow: /a/
Allow:
Disallow:

Sitemap: https://example.com/sitemap.xml

User-agent: Other
Disallow: /b/
`)
	groups, sitemaps := parseRobots(doc)
	if len(groups) != 2 {
		t.Fatalf("parsed %d groups, want 2: %+v", len(groups), groups)
	}
	// Consecutive User-agent lines share one group's rules, per the spec.
	if len(groups[0].agents) != 2 {
		t.Errorf("first group has agents %v, want both", groups[0].agents)
	}
	// An empty Disallow means "nothing is disallowed" and is not a path rule.
	if len(groups[0].rules) != 1 || groups[0].rules[0].path != "/a/" {
		t.Errorf("first group rules = %+v, want only /a/", groups[0].rules)
	}
	if len(sitemaps) != 1 || sitemaps[0] != "https://example.com/sitemap.xml" {
		t.Errorf("sitemaps = %v", sitemaps)
	}
	if groups[1].appliesToASearchCrawler() {
		t.Error(`"Other" should not count as a search crawler`)
	}
}

// A rule before any User-agent line belongs to no group and must not be
// attributed to the first one that follows.
func TestParseRobotsIgnoresRulesBeforeAnyUserAgent(t *testing.T) {
	groups, _ := parseRobots([]byte("Disallow: /\nUser-agent: *\nAllow: /\n"))
	if len(groups) != 1 {
		t.Fatalf("parsed %d groups, want 1", len(groups))
	}
	if groups[0].blocks("/") {
		t.Error("a stray Disallow before the first User-agent was attributed to it")
	}
}

func TestRobotsIsOptionalAndUnassessedWhenAbsent(t *testing.T) {
	if got := robotsFindings(t, nil, offeringSitemap("/"), outputcheck.Target{Route: "/"}); got != nil {
		t.Errorf("no robots.txt reported %v", got)
	}
	targets := []outputcheck.Target{{Route: "/", Lang: "en", HTML: completeHead("")}}
	if got := Assessed(targets, Options{BaseURL: base}); contains(got, CheckRobotsAllows) {
		t.Errorf("no robots.txt, yet reported as assessed: %v", got)
	}
	got := Assessed(targets, Options{BaseURL: base, Robots: []byte(openRobots)})
	if !contains(got, CheckRobotsAllows) {
		t.Errorf("robots.txt supplied but not reported as assessed: %v", got)
	}
}
